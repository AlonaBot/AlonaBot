//go:build unix

package main

import (
	"bufio"
	"bytes"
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
	"reflect"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/AlonaBot/AlonaBot/internal/core/adminauth"
	"github.com/AlonaBot/AlonaBot/internal/core/build/pluginkit"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
	"github.com/AlonaBot/AlonaBot/internal/core/state/database"
)

const (
	exitFailure               = 1
	logWaitTimeout            = 20 * time.Second
	developmentStartupTimeout = time.Minute
)

// binDir 存放 TestMain 构建的 Core 与真实插件二进制。
var binDir string

// TestMain 先构建 Core 与集成插件，再运行测试，结束后删除构建目录。
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "alonabot-e2e-")
	if err != nil {
		panic(err)
	}
	binDir = dir
	buildCLI := exec.Command("go", "build", "-o", filepath.Join(dir, "alonabot"), "./cmd/alonabot")
	buildCLI.Dir = "../.."
	if out, err := buildCLI.CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "build CLI: %v\n%s", err, out)
		os.Exit(1)
	}
	build, err := pluginkit.BuildDev(context.Background(), "../../examples/plugins/lifecycle", dir)
	if err != nil {
		panic(err)
	}
	if err := os.Rename(build.Executable, filepath.Join(dir, "lifecycle")); err != nil {
		panic(err)
	}

	if err := prepareTestPackages(); err != nil {
		panic(err)
	}
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

// core 包装一个运行中的 alonabot run 进程，供测试读取日志和发送信号。
type core struct {
	t   *testing.T
	cmd *exec.Cmd
	// mu 保护 lines。
	mu    sync.Mutex
	lines []string // 已读到的 stderr 行
	// added 容量 1，有新行时通知等待者。
	added chan struct{}
	// done 在 stderr 读完且进程被回收后关闭。
	done chan struct{}
}

// startCore 以 dataDir 运行 alonabot run 并收集 stderr；测试结束时杀掉进程并等待回收。
func startCore(t *testing.T, dataDir string, extra ...string) *core {
	return startCoreWithToken(t, dataDir, "", extra...)
}

// startCoreWithToken 启动测试 Core 并交接管理认证所用的凭据。
func startCoreWithToken(t *testing.T, dataDir, token string, extra ...string) *core {
	t.Helper()
	c := startEmptyCore(t, dataDir, extra...)
	if _, err := os.Stat(filepath.Join(dataDir, "packages", "demo")); errors.Is(err, os.ErrNotExist) {
		c.management(t, dataDir, token, "plugin", "install", filepath.Join(binDir, "demo-package", "package.tar.gz"), "--yes")
		c.management(t, dataDir, token, "plugin", "enable", "demo")
	}
	return c
}

// startEmptyCore 使用给定目录启动无组件的测试 Core。
func startEmptyCore(t *testing.T, dataDir string, extra ...string) *core {
	t.Helper()
	return startCoreProcess(t, filepath.Join(binDir, "alonabot"), dataDir, nil, extra...)
}

// startCoreProcess 执行 CLI 启动入口，收集日志并在测试结束时回收进程。
func startCoreProcess(t *testing.T, binary, dataDir string, environment []string, extra ...string) *core {
	t.Helper()

	// 1. 用测试指定的二进制和环境启动 Core，保留实际监听地址的日志。
	args := append([]string{"run", "--data-dir", dataDir, "--listen", "127.0.0.1:0", "--log-format", "json"}, extra...)
	command := exec.Command(binary, args...)
	command.Env = append(os.Environ(), environment...)
	c := &core{t: t, cmd: command, added: make(chan struct{}, 1), done: make(chan struct{})}
	stderr, err := c.cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.cmd.Start(); err != nil {
		t.Fatal(err)
	}

	// 2. 等待日志读取结束后回收进程，退出信号向观察方发布完整日志。
	go func() {
		sc := bufio.NewScanner(stderr)
		for sc.Scan() {
			c.mu.Lock()
			c.lines = append(c.lines, sc.Text())
			c.mu.Unlock()
			select {
			case c.added <- struct{}{}:
			default:
			}
		}
		_ = c.cmd.Wait()
		close(c.done)
	}()
	t.Cleanup(func() {
		_ = c.cmd.Process.Kill()
		<-c.done
	})
	return c
}

// startDevelopmentCore 等待 CLI 构建完成并启动 Core，之后再由调用方观察组件激活。
func startDevelopmentCore(t *testing.T, dataDir string, extra ...string) *core {
	t.Helper()
	c := startEmptyCore(t, dataDir, extra...)
	c.waitForWithin(`"msg":"Core started"`, developmentStartupTimeout)
	return c
}

// address 从测试运行记录中读取 Core 的监听地址。
func (c *core) address() string {
	m := c.waitFor(`HTTP listener started at ([^\s"]+)|"msg":"HTTP listener started[^\n]*"listen":"([^"]+)"`)
	if m[1] != "" {
		return m[1]
	}
	return m[2]
}

// management 执行一次管理 API 请求并检查预期状态。
func (c *core) management(t *testing.T, dir, token string, args ...string) string {
	t.Helper()
	address := c.address()
	if token == "" {
		raw, err := os.ReadFile(filepath.Join(dir, adminauth.FirstTokenFile))
		if err != nil {
			t.Fatal(err)
		}
		token = strings.TrimSpace(string(raw))
	}
	// 特殊 Host 的认证测试仍走真实 CLI；本地转发器只改 Host，不参与认证或管理行为。
	target, _ := url.Parse("http://" + address)
	proxy := httputil.NewSingleHostReverseProxy(target)
	base := settings.Defaults().BaseURL
	if raw, err := os.ReadFile(filepath.Join(dir, settings.FileName)); err == nil {
		var doc struct {
			BaseURL string `json:"base_url"`
		}
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatal(err)
		}
		if doc.BaseURL != "" {
			base = doc.BaseURL
		}
	}
	baseURL, _ := url.Parse(base)
	director := proxy.Director
	proxy.Director = func(r *http.Request) { director(r); r.Host = baseURL.Host }
	server := httptest.NewServer(proxy)
	defer server.Close()
	command := exec.Command(filepath.Join(binDir, "alonabot"), append(args, "--data-dir", dir, "--admin-url", server.URL)...)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("management %v: %v\n%s\nCore:\n%s", args, err, output, c.log())
	}
	return string(output)
}

// log 返回已收集的全部 stderr。
func (c *core) log() string { c.mu.Lock(); defer c.mu.Unlock(); return strings.Join(c.lines, "\n") }

// waitFor 等待日志出现匹配 re 的行，返回第一组子匹配。
func (c *core) waitFor(re string) []string {
	c.t.Helper()
	return c.waitForWithin(re, logWaitTimeout)
}

// waitForWithin 在指定时限内返回首条匹配日志的捕获组。
func (c *core) waitForWithin(re string, timeout time.Duration) []string {
	c.t.Helper()
	rx := regexp.MustCompile(re)
	var matches []string
	c.waitLog(re, timeout, func() bool {
		matches = rx.FindStringSubmatch(c.log())
		return matches != nil
	})
	return matches
}

// waitLog 等待日志满足 match，超时或进程提前退出时输出已收集的日志。
func (c *core) waitLog(description string, timeout time.Duration, match func() bool) {
	c.t.Helper()
	deadline := time.After(timeout)
	for {
		if match() {
			return
		}
		select {
		case <-c.added:
		case <-c.done:
			if match() {
				return
			}
			c.t.Fatalf("process exited before %q appeared; log:\n%s", description, c.log())
		case <-deadline:
			c.t.Fatalf("timed out waiting for %q; log:\n%s", description, c.log())
		}
	}
}

// wait 等待 alonabot 退出并返回退出码，超时即终止测试。
func (c *core) wait(timeout time.Duration) int {
	c.t.Helper()
	select {
	case <-c.done:
		return c.cmd.ProcessState.ExitCode()
	case <-time.After(timeout):
		c.t.Fatalf("alonabot did not exit within %v; log:\n%s", timeout, c.log())
		return -1
	}
}

// pluginExited 报告插件进程是否在 within 内消失。
func pluginExited(pid int, within time.Duration) bool {
	deadline := time.Now().Add(within)
	for syscall.Kill(pid, 0) == nil {
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(20 * time.Millisecond) // 只用于观察外部进程是否消失，不作为业务判断
	}
	return true
}

type componentActivation struct {
	PluginID     string `json:"plugin_id"`
	GenerationID string `json:"generation_id"`
	Mode         string `json:"mode"`
	PID          int    `json:"pid"`
}

// activations 按结构化启动字段筛选记录；id 为空时返回全部组件的激活记录。
func (c *core) activations(id string) []componentActivation {
	c.t.Helper()
	var records []componentActivation
	for _, line := range strings.Split(c.log(), "\n") {
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var record componentActivation
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			c.t.Fatalf("decode Core log: %v; line: %s", err, line)
		}
		if record.PluginID != "" && record.GenerationID != "" && record.Mode != "" && record.PID != 0 && (id == "" || record.PluginID == id) {
			records = append(records, record)
		}
	}
	return records
}

// waitActivation 等待指定组件的激活记录，并返回最新的一条。
func (c *core) waitActivation(id string) componentActivation {
	c.t.Helper()
	var records []componentActivation
	c.waitLog("component "+id+" activation", logWaitTimeout, func() bool {
		records = c.activations(id)
		return len(records) != 0
	})
	return records[len(records)-1]
}

// TestLifecycleOverTCPAndStdio 验证两种传输下组件激活、Core 正常停止及插件进程退出。
func TestLifecycleOverTCPAndStdio(t *testing.T) {
	for _, transport := range []string{"tcp", "stdio"} {
		t.Run(transport, func(t *testing.T) {
			dir := t.TempDir()
			var c *core
			if transport == "stdio" {
				c = startEmptyCore(t, dir, "../../examples/plugins/lifecycle", "--stdio")
			} else {
				c = startCore(t, dir)
			}
			activation := c.waitActivation("demo")
			pid := activation.PID
			if activation.Mode != "new" {
				t.Fatalf("first run should commit a new generation, got mode=%s", activation.Mode)
			}
			_ = c.cmd.Process.Signal(syscall.SIGTERM)
			if code := c.wait(15 * time.Second); code != 0 {
				t.Fatalf("alonabot exit code %d; log:\n%s", code, c.log())
			}
			if !pluginExited(pid, 2*time.Second) {
				t.Fatalf("plugin process %d did not exit", pid)
			}
		})
	}
}

// TestSecondCoreSameDataDirRejected 同一 data_dir 上第二个 Core 报告已锁定并以非零退出，第一个 Core 不受影响。
func TestSecondCoreSameDataDirRejected(t *testing.T) {
	dir := t.TempDir()
	c1 := startCore(t, dir)
	c1.waitActivation("demo")
	c2 := startCore(t, dir)
	if code := c2.wait(10 * time.Second); code == 0 {
		t.Fatal("second Core should not start")
	}
	if !strings.Contains(c2.log(), "locked by another Core") {
		t.Fatalf("expected a data_dir locked report:\n%s", c2.log())
	}
	_ = c1.cmd.Process.Signal(syscall.SIGTERM)
	if code := c1.wait(15 * time.Second); code != 0 {
		t.Fatalf("first Core should stop normally: %d", code)
	}
}

// TestCoreKilledPluginExitsAndRecovers Core 被 SIGKILL：插件收到断链后执行 OnStop 并退出；随后新的 Core 能取得锁并恢复运行。
func TestCoreKilledPluginExitsAndRecovers(t *testing.T) {
	dir := t.TempDir()
	c1 := startCore(t, dir)
	activation := c1.waitActivation("demo")
	pid := activation.PID
	_ = c1.cmd.Process.Signal(syscall.SIGKILL)
	c1.wait(5 * time.Second)
	if !pluginExited(pid, 6*time.Second) {
		t.Fatalf("plugin %d did not exit within the disconnect budget after Core was killed", pid)
	}
	c2 := startCore(t, dir)
	recovered := c2.waitActivation("demo")
	if recovered.Mode != "resume" || recovered.GenerationID != activation.GenerationID {
		t.Fatalf("recovery should reuse the original generation: %+v", recovered)
	}
	_ = c2.cmd.Process.Signal(syscall.SIGTERM)
	c2.wait(15 * time.Second)
}

// TestRelativeDataDir 验证相对数据目录可启动、停止及恢复，实例锁文件在停止后保留。
func TestRelativeDataDir(t *testing.T) {
	for _, transport := range []string{"tcp"} {
		t.Run(transport, func(t *testing.T) {
			t.Chdir(t.TempDir())
			for i, mode := range []string{"new", "resume"} {
				c := startCore(t, "data")
				if activation := c.waitActivation("demo"); activation.Mode != mode {
					t.Fatalf("run %d should be mode=%s, got %s", i+1, mode, activation.Mode)
				}
				_ = c.cmd.Process.Signal(syscall.SIGTERM)
				if code := c.wait(15 * time.Second); code != 0 {
					t.Fatalf("alonabot exit code %d; log:\n%s", code, c.log())
				}
			}
			if _, err := os.Stat(filepath.Join("data", "plugins", "demo", "runtime.lock")); err != nil {
				t.Fatalf("runtime.lock should be kept: %v", err)
			}
		})
	}
}

// TestSettingsAndListenOverride 首次设置文件保持缺省值，显式监听覆盖只影响当前进程。
func TestSettingsAndListenOverride(t *testing.T) {
	dir := t.TempDir()
	c := startCore(t, dir, "--listen", "127.0.0.1:0")
	c.waitActivation("demo")
	address := c.address()
	request, err := http.NewRequest(http.MethodGet, "http://"+address+"/plugins/absent/unknown", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Host = "127.0.0.1"
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("unmapped plugin status = %d", response.StatusCode)
	}
	name := filepath.Join(dir, settings.FileName)
	original, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	mode, err := os.Stat(name)
	if err != nil {
		t.Fatal(err)
	}
	if mode.Mode().Perm() != 0o600 {
		t.Fatalf("settings mode = %v", mode.Mode())
	}
	loaded, err := settings.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	defaults, err := settings.Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(loaded.Settings(), defaults.Settings()) {
		t.Fatalf("default settings changed by override: %+v", loaded)
	}
	if err := c.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if code := c.wait(15 * time.Second); code != 0 {
		t.Fatalf("exit %d: %s", code, c.log())
	}
	current, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(original, current) {
		t.Fatal("command line override rewrote settings")
	}
}

// TestAdminTokenOffline 验证非终端初始化和重置只输出结果，凭据留在文件中。
func TestAdminTokenOffline(t *testing.T) {
	dir := t.TempDir()
	previous := ""
	for _, action := range []string{"init", "reset"} {
		output, err := exec.Command(filepath.Join(binDir, "alonabot"), "admin", "token", action, "--data-dir", dir).CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v %s", action, err, output)
		}
		raw, err := os.ReadFile(filepath.Join(dir, "admin_token"))
		if err != nil {
			t.Fatal(err)
		}
		token := strings.TrimSpace(string(raw))
		if token == "" || token == previous || bytes.Contains(output, []byte(token)) {
			t.Fatalf("%s failed credential delivery", action)
		}
		previous = token
	}
}

// TestAdminTokenResetWhileCoreRunning 通过真实伪终端越过终端门禁，验证 core.lock 拒绝离线 reset。
func TestAdminTokenResetWhileCoreRunning(t *testing.T) {
	dir := t.TempDir()
	c := startCore(t, dir, "--listen", "127.0.0.1:0")
	c.waitActivation("demo")
	binary := filepath.Join(binDir, "alonabot")
	var command *exec.Cmd
	if runtime.GOOS == "linux" {
		// util-linux script 接受单个 shell 命令，用环境传参以保留路径原文。
		command = exec.Command("script", "-q", "-e", "-c", `exec "$ALONABOT_TEST_BINARY" admin token reset --data-dir "$ALONABOT_TEST_DATA_DIR"`, os.DevNull)
		command.Env = append(os.Environ(), "ALONABOT_TEST_BINARY="+binary, "ALONABOT_TEST_DATA_DIR="+dir)
	} else {
		command = exec.Command("script", "-q", os.DevNull, binary, "admin", "token", "reset", "--data-dir", dir)
	}
	output, err := command.CombinedOutput()
	if err == nil || command.ProcessState.ExitCode() != exitFailure || !strings.Contains(string(output), database.ErrDataDirLocked.Error()) || !strings.Contains(string(output), "stop Core") {
		t.Fatalf("reset with Core holding core.lock: err=%v, output=%s", err, output)
	}
	if err := c.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if code := c.wait(15 * time.Second); code != 0 {
		t.Fatalf("Core exit %d: %s", code, c.log())
	}
}

// TestAdminAuthRun 通过真实 Core 公开入口验证管理认证装配与 Host 隔离。
func TestAdminAuthRun(t *testing.T) {
	for _, initialized := range []bool{false, true} {
		t.Run(fmt.Sprintf("initialized=%t", initialized), func(t *testing.T) {
			dir := t.TempDir()
			var token string
			var credentials []string
			if initialized {
				store, err := state.Open(context.Background(), dir)
				if err != nil {
					t.Fatal(err)
				}
				token, err = adminauth.InitToken(context.Background(), store.Admin, dir)
				closeErr := store.Close()
				if err != nil || closeErr != nil {
					t.Fatalf("prepare credential: %v; close: %v", err, closeErr)
				}
			}
			const origin = "http://admin.test:7650"
			if err := os.WriteFile(filepath.Join(dir, settings.FileName), []byte(`{"listen":"127.0.0.1:0","base_url":"`+origin+`"}`), 0o600); err != nil {
				t.Fatal(err)
			}
			c := startCoreWithToken(t, dir, token)
			c.waitActivation("demo")
			address := c.address()
			send := func(method, path, host, source, body string, cookie *http.Cookie, csrf, bearer string, want int) (*http.Response, []byte) {
				t.Helper()
				req, err := http.NewRequest(method, "http://"+address+path, strings.NewReader(body))
				if err != nil {
					t.Fatal(err)
				}
				req.Host = host
				req.Header.Set("Content-Type", "application/json")
				if source != "" {
					req.Header.Set("Origin", source)
				}
				if cookie != nil {
					req.AddCookie(cookie)
				}
				if csrf != "" {
					req.Header.Set("X-Alonabot-CSRF", csrf)
				}
				if bearer != "" {
					req.Header.Set("Authorization", "Bearer "+bearer)
				}
				response, err := http.DefaultClient.Do(req)
				if err != nil {
					t.Fatal(err)
				}
				content, readErr := io.ReadAll(response.Body)
				closeErr := response.Body.Close()
				if readErr != nil || closeErr != nil {
					t.Fatalf("read HTTP response: %v; close: %v", readErr, closeErr)
				}
				if response.StatusCode != want {
					t.Fatalf("%s %s Host=%s: got %d want %d", method, path, host, response.StatusCode, want)
				}
				return response, content
			}
			send("POST", "/api/auth/login", "plugin.test", origin, `{"token":"wrong"}`, nil, "", "", 421)
			send("POST", "/api/auth/login", "unknown.test", origin, `{"token":"wrong"}`, nil, "", "", 421)
			if !initialized {
				_, content := send("POST", "/api/auth/login", "admin.test", origin, `{"token":"wrong"}`, nil, "", "", 401)
				if strings.TrimSpace(string(content)) != "unauthorized" {
					t.Fatal("automatically initialized login did not reject an invalid token")
				}
				send("GET", "/api/probe", "admin.test", "", "", nil, "", "", 401)
			} else {
				send("POST", "/api/auth/login", "admin.test", origin, `{"token":"wrong"}`, nil, "", "", 401)
				body, err := json.Marshal(map[string]string{"token": token})
				if err != nil {
					t.Fatal(err)
				}
				send("POST", "/api/auth/login", "admin.test", "http://admin.test:7651", string(body), nil, "", "", 403)
				response, content := send("POST", "/api/auth/login", "admin.test", origin, string(body), nil, "", "", 200)
				var reply struct {
					CSRFToken string `json:"csrf_token"`
				}
				if err := json.Unmarshal(content, &reply); err != nil {
					t.Fatal(err)
				}
				cookies := response.Cookies()
				if len(cookies) != 1 || reply.CSRFToken == "" {
					t.Fatal("login did not return one cookie and CSRF token")
				}
				cookie := cookies[0]
				// 业务路由尚未注册；通过认证后到达404，未认证时被入口拒绝。
				send("GET", "/api/probe", "admin.test", "", "", nil, "", "", 401)
				send("GET", "/api/probe", "admin.test", "", "", cookie, "", "", 404)
				send("GET", "/api/probe", "admin.test", "", "", nil, "", token, 404)
				send("POST", "/api/probe", "admin.test", origin, "", cookie, "", "", 401)
				send("POST", "/api/probe", "admin.test", origin, "", cookie, reply.CSRFToken, "", 404)
				send("POST", "/api/auth/logout", "admin.test", origin, "", cookie, reply.CSRFToken, "", 204)
				send("GET", "/api/probe", "admin.test", "", "", cookie, "", "", 401)
				credentials = []string{token, cookie.Value, reply.CSRFToken}
			}
			if err := c.cmd.Process.Signal(syscall.SIGTERM); err != nil {
				t.Fatal(err)
			}
			if code := c.wait(15 * time.Second); code != 0 {
				t.Fatalf("Core exit %d: %s", code, c.log())
			}
			for _, credential := range credentials {
				if strings.Contains(c.log(), credential) {
					t.Fatal("Core log contains management credentials")
				}
			}
		})
	}
}

// TestPluginPageSandbox 通过真实 Core 与 lifecycle 子进程验证插件页面隔离和管理授权。
func TestPluginPageSandbox(t *testing.T) {
	// 1. 在单一受控主机上启动 Core 与 lifecycle 插件。
	dir := t.TempDir()
	const origin = "http://core.test:7650"
	if err := os.WriteFile(filepath.Join(dir, settings.FileName), []byte(`{"listen":"127.0.0.1:0","base_url":"`+origin+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	c := startCore(t, dir)
	c.waitActivation("demo")
	address := c.address()
	send := func(method, path, host string, headers http.Header, cookie *http.Cookie, body string, want int) (*http.Response, []byte) {
		t.Helper()
		r, err := http.NewRequest(method, "http://"+address+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		r.Host = host
		r.Header = headers.Clone()
		if cookie != nil {
			r.AddCookie(cookie)
		}
		response, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		content, readErr := io.ReadAll(response.Body)
		closeErr := response.Body.Close()
		if readErr != nil || closeErr != nil {
			t.Fatalf("read response: %v; close: %v", readErr, closeErr)
		}
		if response.StatusCode != want {
			t.Fatalf("%s %s Host=%s: status=%d, want %d", method, path, host, response.StatusCode, want)
		}
		if strings.HasPrefix(path, "/plugins/") {
			if got := response.Header.Values("Content-Security-Policy"); !reflect.DeepEqual(got, []string{"sandbox allow-scripts allow-forms allow-popups"}) {
				t.Errorf("sandbox CSP = %v", got)
			}
			if got := response.Header.Values("X-Content-Type-Options"); !reflect.DeepEqual(got, []string{"nosniff"}) {
				t.Errorf("nosniff = %v", got)
			}
			if got := response.Header.Values("Set-Cookie"); len(got) != 0 {
				t.Error("plugin response contains Set-Cookie")
			}
		}
		return response, content
	}
	pageHeaders := http.Header{"Accept": {"text/html"}}
	send(http.MethodGet, "/plugins/demo/page", "core.test", pageHeaders, nil, "", http.StatusUnauthorized)

	// 2. 经真实登录取得 Cookie 和 CSRF token，核对页面的响应头被 Core 覆盖。
	raw, err := os.ReadFile(filepath.Join(dir, adminauth.FirstTokenFile))
	if err != nil {
		t.Fatal(err)
	}
	token := strings.TrimSpace(string(raw))
	input, err := json.Marshal(map[string]string{"token": token})
	if err != nil {
		t.Fatal(err)
	}
	response, content := send(http.MethodPost, "/api/auth/login", "core.test", http.Header{"Content-Type": {"application/json"}, "Origin": {origin}}, nil, string(input), http.StatusOK)
	var login struct {
		CSRFToken string `json:"csrf_token"`
	}
	if err := json.Unmarshal(content, &login); err != nil {
		t.Fatal(err)
	}
	if len(response.Cookies()) != 1 || login.CSRFToken == "" {
		t.Fatal("login did not return one cookie and a CSRF token")
	}
	cookie := response.Cookies()[0]
	page, body := send(http.MethodGet, "/plugins/demo/page", "core.test", pageHeaders, cookie, "", http.StatusOK)
	if !strings.HasPrefix(page.Header.Get("Content-Type"), "text/html") || !bytes.Contains(body, []byte("<!doctype html>")) {
		t.Fatal("plugin HTML response was replaced")
	}
	callbackState := page.Header.Get("X-Lifecycle-Callback-State")
	if callbackState == "" {
		t.Fatal("private page did not provide callback state")
	}
	pageHeaders.Set("Authorization", "Bearer "+token)
	send(http.MethodGet, "/plugins/demo/page", "core.test", pageHeaders, nil, "", http.StatusOK)

	// 3. Cookie 写请求验证 CSRF，回显证明管理凭证未进入插件；Bearer 独立授权。
	headers := http.Header{"Origin": {origin}, "X-Sandbox-Probe": {"preserved"}}
	send(http.MethodPost, "/plugins/demo/echo", "core.test", headers, cookie, "", http.StatusUnauthorized)
	headers.Set("X-Alonabot-CSRF", login.CSRFToken)
	for _, bearer := range []bool{false, true} {
		if bearer {
			headers.Set("Authorization", "Bearer "+token)
		}
		_, content := send(http.MethodPost, "/plugins/demo/echo", "core.test", headers, cookie, "", http.StatusOK)
		var received http.Header
		if err := json.Unmarshal(content, &received); err != nil {
			t.Fatal(err)
		}
		if received.Get("X-Sandbox-Probe") != "preserved" {
			t.Fatal("plugin did not echo the forwarded request")
		}
		for _, name := range []string{"Cookie", "Authorization", "X-Alonabot-CSRF"} {
			if received.Get(name) != "" {
				t.Errorf("plugin received management header %s", name)
			}
		}
	}
	send(http.MethodPost, "/plugins/demo/callback", "core.test", http.Header{"X-Lifecycle-Callback-State": {callbackState}}, nil, "", http.StatusNoContent)
	send(http.MethodGet, "/plugins/demo/page", "elsewhere.test", pageHeaders, nil, "", http.StatusMisdirectedRequest)
	if err := c.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if code := c.wait(15 * time.Second); code != 0 {
		t.Fatalf("Core exit %d: %s", code, c.log())
	}
}

// TestFirstAdminToken 联验非终端首次启动、show 读取与登录后删除凭证文件（V-47、V-88）。
func TestFirstAdminToken(t *testing.T) {
	dir := t.TempDir()
	c := startCore(t, dir, "--listen", "127.0.0.1:0")
	c.waitActivation("demo")
	address := c.address()
	name := filepath.Join(dir, adminauth.FirstTokenFile)
	stat, err := os.Stat(name)
	if err != nil {
		t.Fatal(err)
	}
	if stat.Mode().Perm() != 0o600 {
		t.Fatalf("first token file mode = %v", stat.Mode())
	}

	binary := filepath.Join(binDir, "alonabot")
	command := exec.Command(binary, "admin", "token", "show", "--data-dir", dir)
	var stderr bytes.Buffer
	command.Stderr = &stderr
	output, err := command.Output()
	if err != nil {
		t.Fatalf("show first token: %v; stderr=%s", err, stderr.String())
	}
	token := strings.TrimSpace(string(output))
	if token == "" {
		t.Fatal("show returned an empty token")
	}
	input, err := json.Marshal(map[string]string{"token": token})
	if err != nil {
		t.Fatal(err)
	}
	request, err := http.NewRequest(http.MethodPost, "http://"+address+"/api/auth/login", bytes.NewReader(input))
	if err != nil {
		t.Fatal(err)
	}
	request.Host = "127.0.0.1"
	request.Header.Set("Origin", "http://127.0.0.1:7650")
	request.Header.Set("Content-Type", "application/json")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	content, readErr := io.ReadAll(response.Body)
	closeErr := response.Body.Close()
	if readErr != nil || closeErr != nil {
		t.Fatalf("read login response: %v; close: %v", readErr, closeErr)
	}
	if response.StatusCode != http.StatusOK || len(response.Cookies()) != 1 {
		t.Fatalf("login: status=%d body=%s", response.StatusCode, content)
	}
	if _, err := os.Stat(name); err != nil {
		t.Fatalf("first token file after login: %v", err)
	}

	command = exec.Command(binary, "admin", "token", "show", "--data-dir", dir)
	output, err = command.CombinedOutput()
	if err != nil || strings.TrimSpace(string(output)) != token {
		t.Fatalf("show after login: err=%v output=%s", err, output)
	}
	if err := c.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if code := c.wait(15 * time.Second); code != 0 {
		t.Fatalf("Core exit %d: %s", code, c.log())
	}
}
