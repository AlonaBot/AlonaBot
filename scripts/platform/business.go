package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
)

const (
	showcasePackageID   = "showcase"
	echoPackageID       = "echo"
	treePackageID       = "platform-tree"
	coreConfigFile      = "core_config.json"
	firstTokenFile      = "admin_token"
	csrfHeader          = "X-Alonabot-CSRF"
	verificationBaseURL = "http://127.0.0.1:7650" // 受控 Host/Origin；实际 Listener 使用独立动态端口。
)

type httpObservation struct {
	Method       string `json:"method"`
	Path         string `json:"path"`
	RequestBody  string `json:"request_body,omitempty"`
	Status       int    `json:"status"`
	Location     string `json:"location,omitempty"`
	ResponseBody string `json:"response_body"`
}

type adminSession struct {
	report  *report
	core    *coreProcess
	base    *url.URL
	cookies []*http.Cookie
	csrf    string
}

// business 启动真实 Core，验证首次管理认证、示例包安装和管理操作。
func (r *report) business(ctx context.Context, opt options) (err error) {
	defer func() { r.currentRun = nil }()

	// 1. 归档由调用者构建；先读取其中的真实 build-info，再经正式 CLI 安装。
	ids := []string{echoPackageID, showcasePackageID, treePackageID}
	archives, err := r.exampleArchives(ids)
	if err != nil {
		return err
	}
	config := map[string]any{"base_url": verificationBaseURL}
	raw, err := json.Marshal(config)
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(r.DataDir, coreConfigFile), raw, privateFileMode); err != nil {
		return err
	}
	core, startErr := r.startCore(ctx, opt)
	if core != nil {
		defer func() { err = errors.Join(err, core.stop()) }()
	}
	if startErr != nil {
		return startErr
	}

	// 2. 核对首次凭证并登录；成功的凭证读取与登录回执在报告中脱敏。
	session, err := r.loginFirstAdministrator(ctx, core)
	if err != nil {
		return err
	}

	// 3. 动态监听地址沿用集成测试的 Host 转发器，认证仍由真实 Core 完成。
	cli, err := session.cliProxy()
	if err != nil {
		return err
	}
	defer cli.Close()
	for _, id := range ids {
		if err := r.command(ctx, "install_"+id, opt.core, "plugin", "install", archives[id], "--yes", "--admin-url", cli.URL, "--data-dir", r.DataDir); err != nil {
			return err
		}
		if _, err := session.request(ctx, "enable_"+id, http.MethodPost, "/api/v1/packages/enable", map[string]string{"id": id}, http.StatusOK, false); err != nil {
			return err
		}
	}
	raw, err = session.request(ctx, "activated_packages", http.MethodGet, "/api/v1/packages", nil, http.StatusOK, false)
	if err != nil {
		return err
	}
	var installed []struct {
		ID, Active, State string
		Enabled           bool
	}
	if err := json.Unmarshal(raw, &installed); err != nil {
		return err
	}
	for _, id := range ids {
		found := false
		for _, item := range installed {
			if item.ID == id && item.Enabled && item.Active != "" && item.State == "Activated" {
				found = true
			}
		}
		if !found {
			return fmt.Errorf("component %s is not activated: %s", id, raw)
		}
	}

	// 4. 经 Core 访问示例状态与页面，检查页面含有 window.AlonaBot 字样。
	if raw, err := session.request(ctx, "showcase_status", http.MethodGet, "/plugins/showcase/status", nil, http.StatusOK, false); err != nil {
		return err
	} else if string(raw) != "ok" {
		return fmt.Errorf("unexpected showcase status: %s", raw)
	}
	if raw, err := session.request(ctx, "showcase_page", http.MethodGet, "/plugins/showcase/page", nil, http.StatusOK, false); err != nil {
		return err
	} else if !bytes.Contains(raw, []byte("window.AlonaBot")) {
		return errors.New("showcase page is missing the WebUI bridge usage")
	}
	if err := r.lifecycle(ctx, opt, session, ids); err != nil {
		return err
	}
	if r.CGO != nil {
		return r.runCGO(ctx, opt, session, ids)
	}
	return nil
}

// exampleArchives 找出每个示例的本机归档，并在报告中登记入口构建信息。
func (r *report) exampleArchives(ids []string) (map[string]string, error) {
	archives := make(map[string]string)
	if err := r.step("example_packages", func(_ *stepResult) error {
		for _, id := range ids {
			for _, asset := range r.Assets {
				if strings.HasPrefix(filepath.Base(asset.Path), id+"-") && strings.HasSuffix(asset.Path, "-"+runtime.GOOS+"-"+runtime.GOARCH+".tar.gz") {
					if archives[id] != "" {
						return fmt.Errorf("multiple candidate archives for %s: %s and %s", id, archives[id], asset.Path)
					}
					archives[id] = asset.Path
				}
			}
			if archives[id] == "" {
				return fmt.Errorf("missing current-platform archive for %s in %s", id, r.Packages)
			}
			build, err := packageBuild(archives[id])
			if err != nil {
				return err
			}
			r.Components = append(r.Components, build)
		}
		return nil
	}); err != nil {
		return nil, err
	}
	return archives, nil
}

// loginFirstAdministrator 验证首次凭证和登录回执，返回可调用管理端点的会话。
func (r *report) loginFirstAdministrator(ctx context.Context, core *coreProcess) (*adminSession, error) {
	// 1. 比对非终端 CLI 与私有文件中的首次凭证。
	// 命令成功时，凭证只在内存与私有文件中保留，报告隐藏命令输出。
	var token string
	if err := r.step("first_token_show", func(step *stepResult) error {
		path := filepath.Join(r.DataDir, firstTokenFile)
		info, err := os.Stat(path)
		if err != nil {
			return err
		}
		if runtime.GOOS != "windows" && info.Mode().Perm() != privateFileMode {
			return fmt.Errorf("first token permissions %v, want %o", info.Mode(), privateFileMode)
		}
		argv := []string{core.run.Command[0], "admin", "token", "show", "--data-dir", r.DataDir}
		command := exec.CommandContext(ctx, argv[0], argv[1:]...)
		command.Dir = r.Directory
		step.Command, step.Directory = argv, command.Dir
		output, err := command.CombinedOutput()
		if command.ProcessState != nil {
			code := command.ProcessState.ExitCode()
			step.ExitCode = &code
		}
		if err != nil {
			step.Output = string(output)
			return fmt.Errorf("show first token: %w", err)
		}
		step.OutputRedacted = true
		token = strings.TrimSpace(string(output))
		fileToken, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if token == "" || token != strings.TrimSpace(string(fileToken)) {
			return errors.New("admin token show differs from the first token file")
		}
		return nil
	}); err != nil {
		return nil, err
	}

	// 2. 根据 Core 设置的 base_url 创建管理会话，先确认无凭证请求会被拒绝。
	var settings struct {
		BaseURL string `json:"base_url"`
	}
	raw, err := os.ReadFile(filepath.Join(r.DataDir, coreConfigFile))
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(raw, &settings); err != nil {
		return nil, err
	}
	base, err := url.Parse(settings.BaseURL)
	if err != nil {
		return nil, err
	}
	session := &adminSession{report: r, core: core, base: base}
	if _, err := session.request(ctx, "unauthenticated_packages", http.MethodGet, "/api/v1/packages", nil, http.StatusUnauthorized, false); err != nil {
		return nil, err
	}

	// 3. 登录并保存 CSRF token，再核对首次凭证文件仍在。
	raw, err = session.request(ctx, "first_login", http.MethodPost, "/api/auth/login", map[string]string{"token": token}, http.StatusOK, true)
	if err != nil {
		return nil, err
	}
	var login struct {
		CSRFToken string `json:"csrf_token"`
	}
	if err := json.Unmarshal(raw, &login); err != nil {
		return nil, err
	}
	if len(session.cookies) != 1 || login.CSRFToken == "" {
		return nil, errors.New("login did not establish one cookie and a CSRF token")
	}
	session.csrf = login.CSRFToken
	if _, err := os.Stat(filepath.Join(r.DataDir, firstTokenFile)); err != nil {
		return nil, errors.Join(errors.New("admin token file missing after login"), err)
	}
	return session, nil
}

// cliProxy 通过本地代理把 CLI 请求转发至本次运行的管理服务。
func (s *adminSession) cliProxy() (*httptest.Server, error) {
	target, err := url.Parse("http://" + s.core.run.Address)
	if err != nil {
		return nil, err
	}

	proxy := &httputil.ReverseProxy{
		Rewrite: func(request *httputil.ProxyRequest) {
			request.SetURL(target)
			request.Out.Host = s.base.Host
		},
	}
	return httptest.NewServer(proxy), nil
}

// request 经管理端点执行请求，记录可公开的输入和响应并核对返回状态。
func (s *adminSession) request(ctx context.Context, name, method, path string, input any, expected int, credential bool) ([]byte, error) {
	var result []byte
	err := s.report.step(name, func(step *stepResult) error {
		// 1. 构建带会话凭据的管理请求，只记录允许公开的请求内容。
		ctx, cancel := context.WithTimeout(ctx, observationDeadline)
		defer cancel()
		var body []byte
		if input != nil {
			var err error
			body, err = json.Marshal(input)
			if err != nil {
				return err
			}
		}

		evidence := &httpObservation{Method: method, Path: path}
		step.HTTP = evidence
		step.OutputRedacted = credential
		if !credential {
			evidence.RequestBody = string(body)
		}

		request, err := http.NewRequestWithContext(ctx, method, "http://"+s.core.run.Address+path, bytes.NewReader(body))
		if err != nil {
			return err
		}
		request.Host = s.base.Host
		request.Header.Set("Origin", s.base.String())
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set(csrfHeader, s.csrf)
		for _, cookie := range s.cookies {
			request.AddCookie(cookie)
		}

		// 2. 请求端点并保留原始响应；跟随跳转会掩盖被测端点的状态。
		client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		response, err := client.Do(request)
		if err != nil {
			return err
		}

		// 3. 记录原响应并关闭响应体。凭证请求状态符合预期时隐藏正文并更新 Cookie。
		evidence.Status = response.StatusCode
		evidence.Location = response.Header.Get("Location")
		result, err = io.ReadAll(response.Body)
		if !credential || response.StatusCode != expected {
			evidence.ResponseBody = string(result)
		}
		if err := errors.Join(err, response.Body.Close()); err != nil {
			return err
		}

		if response.StatusCode != expected {
			return fmt.Errorf("%s %s: got HTTP %d, want %d", method, path, response.StatusCode, expected)
		}
		if credential {
			s.cookies = response.Cookies()
		}
		return nil
	})
	return result, err
}

// packageBuild 从组件安装包读取入口的 Go 构建信息。
func packageBuild(path string) (result candidate, err error) {
	// 1. 打开 gzip/tar 归档并登记清理，遍历到 build-info 条目。
	file, err := os.Open(path)
	if err != nil {
		return result, err
	}
	defer func() { err = errors.Join(err, file.Close()) }()

	compressed, err := gzip.NewReader(file)
	if err != nil {
		return result, err
	}
	defer func() { err = errors.Join(err, compressed.Close()) }()
	archive := tar.NewReader(compressed)
	for {
		header, err := archive.Next()
		if errors.Is(err, io.EOF) {
			return result, fmt.Errorf("missing build-info in %s", path)
		}
		if err != nil {
			return result, err
		}
		if header.Name != "build-info" {
			continue
		}

		// 2. 从条目恢复构建信息，保留 Go 版本原文并核对归档目标平台。
		raw, err := io.ReadAll(archive)
		if err != nil {
			return result, err
		}
		build, err := debug.ParseBuildInfo(string(raw))
		if err != nil {
			return result, err
		}
		result = candidate{Path: path, GoVersion: build.GoVersion, Program: build.Path, Module: build.Main, Settings: build.Settings}

		// ParseBuildInfo 保留模块与设置，Go 版本需从 String 输出的首行单独读取。
		firstLine, _, _ := strings.Cut(string(raw), "\n")
		if version, ok := strings.CutPrefix(firstLine, "go\t"); ok {
			result.GoVersion = version
		} else {
			return result, fmt.Errorf("missing Go version in %s build-info", path)
		}

		for _, setting := range build.Settings {
			switch setting.Key {
			case "GOOS":
				result.OS = setting.Value
			case "GOARCH":
				result.Arch = setting.Value
			}
		}

		if result.OS != runtime.GOOS || result.Arch != runtime.GOARCH {
			return result, fmt.Errorf("component %s target %s/%s differs from verifier %s/%s", path, result.OS, result.Arch, runtime.GOOS, runtime.GOARCH)
		}
		return result, nil
	}
}
