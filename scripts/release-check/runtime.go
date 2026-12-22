package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// runtimeHost 持有唯一候选进程；done 关闭后才能读取 waitErr 和完整日志。
type runtimeHost struct {
	ctx                                          context.Context
	binary, cwd, data, evidence, adminURL, token string
	command                                      *exec.Cmd
	done                                         chan struct{}
	waitErr                                      error
	client                                       *http.Client
	sequence                                     int
}

// cliEvidenceError 区分证据保存失败，防止预期的命令拒绝掩盖它。
type cliEvidenceError struct{ err error }

// Error 返回证据保存失败的原始消息。
func (e *cliEvidenceError) Error() string { return e.err.Error() }

// Unwrap 返回底层错误供 errors.Is 和 errors.As 查找。
func (e *cliEvidenceError) Unwrap() error { return e.err }

// startRuntime 启动隔离的发行 Core，并记录本次进程输出及地址。
func startRuntime(ctx context.Context, binary, cwd, data, evidence string) (*runtimeHost, error) {
	// 1. 启动 Core 并打开证据文件。调用方负责停机，日志 goroutine 负责 Wait 和关闭文件。
	h := &runtimeHost{ctx: ctx, binary: binary, cwd: cwd, data: data, evidence: evidence, done: make(chan struct{})}
	// 环境只保留平台运行所需变量，排除调用者的 token、调参及开发注入。
	h.command = exec.Command(binary, "run", "--data-dir", data, "--listen", "127.0.0.1:0", "--console=false", "--log-format", "json")
	h.command.Dir, h.command.Env = cwd, runtimeEnvironment()
	prepareRuntime(h.command)

	output, err := os.OpenFile(filepath.Join(evidence, "core.stdout.log"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, fileMode)
	if err != nil {
		return nil, err
	}
	log, err := os.OpenFile(filepath.Join(evidence, "core.stderr.log"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, fileMode)
	if err != nil {
		return nil, errors.Join(err, output.Close())
	}

	h.command.Stdout = output
	stderr, err := h.command.StderrPipe()
	if err != nil {
		return nil, errors.Join(err, output.Close(), log.Close())
	}
	if err := h.command.Start(); err != nil {
		return nil, errors.Join(err, stderr.Close(), output.Close(), log.Close())
	}

	// 2. 持续保存 stderr 并提取启动事件；读完后再 Wait 和关闭证据文件。
	ready := make(chan string, 1)
	go func() {
		reader := bufio.NewReader(io.TeeReader(stderr, log))
		var address string
		var readErr error
		started, announced := false, false
		for {
			line, err := reader.ReadBytes('\n')
			var event struct {
				Message string `json:"msg"`
				Listen  string `json:"listen"`
			}
			if json.Unmarshal(line, &event) == nil {
				if strings.HasPrefix(event.Message, "HTTP listener started") {
					address = event.Listen
				}
				if strings.HasPrefix(event.Message, "Core started") {
					started = true
				}
				if !announced && started {
					ready <- address
					announced = true
				}
			}

			if err != nil {
				if !errors.Is(err, io.EOF) {
					readErr = err
				}
				break
			}
		}

		h.waitErr = errors.Join(readErr, h.command.Wait(), output.Close(), log.Close())
		close(h.done)
	}()

	// 3. 用就绪事件返回管理地址；提前退出或取消时一并返回已有进程，交由调用方回收。
	select {
	case address := <-ready:
		if _, _, err := net.SplitHostPort(address); err != nil {
			return h, err
		}
		h.adminURL = "http://" + address
		return h, nil
	case <-h.done:
		return h, fmt.Errorf("core exited before readiness: %w", errors.Join(errors.New("missing Core started event"), h.waitErr))
	case <-ctx.Done():
		return h, ctx.Err()
	}
}

// runtimeEnvironment 为本机验证整理启动环境。
func runtimeEnvironment() []string {
	var result []string
	for _, name := range []string{"PATH", "HOME", "TMPDIR", "TMP", "TEMP", "SystemRoot", "WINDIR"} {
		if value, ok := os.LookupEnv(name); ok {
			result = append(result, name+"="+value)
		}
	}
	return result
}

// stop 结束发行验证进程并等待退出，返回停机异常。
func (h *runtimeHost) stop() error {
	select {
	case <-h.done:
		return errors.Join(errors.New("core exited before requested shutdown"), h.waitErr)
	default:
	}
	signalErr := interruptRuntime(h.command.Process)
	if signalErr != nil {
		killErr := h.command.Process.Kill()
		<-h.done
		return errors.Join(signalErr, killErr, h.waitErr)
	}
	select {
	case <-h.done:
		return errors.Join(signalErr, h.waitErr)
	case <-h.ctx.Done():
		killErr := h.command.Process.Kill()
		<-h.done
		return errors.Join(signalErr, h.ctx.Err(), killErr, h.waitErr)
	}
}

// authenticate 只在内存接收 show 输出；证据仅记录权限和成功状态。
func (h *runtimeHost) authenticate() error {
	tokenFile := filepath.Join(h.data, "admin_token")
	if err := checkTokenPermissions(tokenFile); err != nil {
		return err
	}
	command := exec.CommandContext(h.ctx, h.binary, "admin", "token", "show", "--data-dir", h.data)
	command.Dir, command.Env = h.cwd, runtimeEnvironment()
	var stderr bytes.Buffer
	command.Stderr = &stderr
	raw, err := command.Output()
	if err != nil {
		return fmt.Errorf("admin token show: %w: %s", err, stderr.String())
	}
	h.token = strings.TrimSpace(string(raw))
	if h.token == "" {
		return errors.New("admin token show returned an empty token")
	}
	stored, err := os.ReadFile(tokenFile)
	if err != nil {
		return err
	}
	if strings.TrimSpace(string(stored)) != h.token {
		return errors.New("admin token show differs from the first token file")
	}
	return nil
}

// serveManagement 复用候选的随机监听端口，Host 与 Origin 仍遵守实际 base_url。
func (h *runtimeHost) serveManagement() (func() error, error) {
	// 1. 从 Core 设置读取外部 Host 和 Origin，并保存当前监听地址作为转发目标。
	raw, err := os.ReadFile(filepath.Join(h.data, "core_config.json"))
	if err != nil {
		return nil, err
	}
	var settings struct {
		BaseURL string `json:"base_url"`
	}
	if err := json.Unmarshal(raw, &settings); err != nil {
		return nil, err
	}
	base, err := url.Parse(settings.BaseURL)
	if err != nil {
		return nil, err
	}
	if base.Scheme != "http" || base.Host == "" {
		return nil, fmt.Errorf("unexpected initial base_url %q", settings.BaseURL)
	}

	target, err := url.Parse(h.adminURL)
	if err != nil {
		return nil, err
	}

	// 2. 启动本地代理，使用 Core 管理入口要求的 Host 和 Origin。
	proxy := &httputil.ReverseProxy{
		Transport: &http.Transport{Proxy: nil},
		Rewrite: func(request *httputil.ProxyRequest) {
			request.SetURL(target)
			request.Out.Host = base.Host
			request.Out.Header.Set("Origin", base.String())
		},
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	server := &http.Server{Handler: proxy}
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()

	// 3. 将后续管理请求切到代理地址，返回关闭代理及两侧空闲连接的操作。
	h.adminURL = "http://" + listener.Addr().String()
	transport := &http.Transport{Proxy: nil}
	h.client = &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

	return func() error {
		closeErr := server.Close()
		serveErr := <-done
		if errors.Is(serveErr, http.ErrServerClosed) {
			serveErr = nil
		}
		transport.CloseIdleConnections()
		proxy.Transport.(*http.Transport).CloseIdleConnections()
		return errors.Join(closeErr, serveErr)
	}, nil
}

// cli 经本次管理会话运行真实 CLI，并记录命令结果。
func (h *runtimeHost) cli(name string, args ...string) ([]byte, error) {
	// 1. 使用本次运行的目录和管理地址执行真实 CLI，并捕获两路输出。
	args = append(args, "--data-dir", h.data, "--admin-url", h.adminURL)
	command := exec.CommandContext(h.ctx, h.binary, args...)
	command.Dir, command.Env = h.cwd, runtimeEnvironment()
	var stdout, stderr bytes.Buffer
	command.Stdout, command.Stderr = &stdout, &stderr
	err := command.Run()

	// 2. 记录命令、退出码和输出；保存证据的失败单独标记并与命令错误合并。
	h.sequence++
	prefix := filepath.Join(h.evidence, fmt.Sprintf("%02d-%s", h.sequence, name))
	writeErr := errors.Join(os.WriteFile(prefix+".stdout.json", stdout.Bytes(), fileMode), os.WriteFile(prefix+".stderr.log", stderr.Bytes(), fileMode))
	receipt := struct {
		Args     []string `json:"args"`
		ExitCode int      `json:"exit_code"`
		Error    string   `json:"error,omitempty"`
	}{Args: args, ExitCode: -1}
	if command.ProcessState != nil {
		receipt.ExitCode = command.ProcessState.ExitCode()
	}
	if err != nil {
		receipt.Error = err.Error()
	}
	writeErr = errors.Join(writeErr, writeJSON(prefix+".command.json", receipt))
	if writeErr != nil {
		writeErr = &cliEvidenceError{err: writeErr}
	}

	var commandErr error
	if err != nil {
		commandErr = fmt.Errorf("%s: %w; stderr: %s; stdout: %s", name, err, stderr.String(), stdout.String())
	}
	return stdout.Bytes(), errors.Join(commandErr, writeErr)
}

// api 向本次 Core 的管理接口发出请求并记录响应证据。
func (h *runtimeHost) api(name, method, path, body string) ([]byte, error) {
	req, err := http.NewRequestWithContext(h.ctx, method, h.adminURL+path, strings.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+h.token)
	req.Header.Set("Content-Type", "application/json")
	response, err := h.client.Do(req)
	if err != nil {
		return nil, err
	}
	raw, readErr := io.ReadAll(response.Body)
	err = errors.Join(readErr, response.Body.Close(), os.WriteFile(filepath.Join(h.evidence, name+".response"), raw, fileMode))
	if response.StatusCode != http.StatusOK {
		err = errors.Join(err, fmt.Errorf("%s %s: HTTP %d: %s", method, path, response.StatusCode, raw))
	}
	return raw, err
}

// writeJSON 将运行证据编码为 JSON 并写入文件。
func writeJSON(name string, value any) error {
	raw, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(name, append(raw, '\n'), fileMode)
}
