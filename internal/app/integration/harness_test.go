// Package integration 从公开入口启动真实 Core，经管理 API、平台消息和组件 HTTP 验证跨模块行为。
package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AlonaBot/AlonaBot/internal/app"
	"github.com/AlonaBot/AlonaBot/internal/clock"
	"github.com/AlonaBot/AlonaBot/internal/componentresources"
	"github.com/AlonaBot/AlonaBot/internal/development"
	"github.com/AlonaBot/AlonaBot/internal/inproc"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"github.com/AlonaBot/AlonaBot/sdk"
	sdkdebug "github.com/AlonaBot/AlonaBot/sdk/debug"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

// waitLimit 限制条件等待；正常路径由事件立即推进，只有失败时才会用满。
const waitLimit = 20 * time.Second

// TestMain 在子进程中按组件 ID 运行安装包夹具，其余情况执行测试。
func TestMain(m *testing.M) {
	id := os.Getenv(wire.EnvPluginID)
	if id == "" {
		os.Exit(m.Run())
	}
	p, resources := installedPlugin(id)
	if err := inproc.PluginProcess(p, componentresources.Binding{Entry: inproc.PluginEntry(p), Resources: resources}); err != nil {
		slog.Error("component process failed", "error", err)
		os.Exit(1)
	}
	os.Exit(0)
}

// setup 描述一次 Core 启动；零值只带回环平台。
type setup struct {
	dir        string         // 为空时新建临时目录；重启用例复用原目录。
	settings   map[string]any // 首次启动写入 core_config.json 的附加字段。
	components []development.Component
	args       []string
	stdio      bool
	restart    bool // 声明调用入口会接管重启。
	clock      *clock.Manual
	webUI      fs.FS
	onSend     sendHook
}

// bot 持有一个运行中的 Core、它的回环平台和管理凭证。
type bot struct {
	*app.Core
	t        *testing.T
	dir      string
	platform *loopPlatform
	client   *sdkdebug.Client
	stop     func() // 可重复调用；等待 Core 报告停止结果。
}

// boot 启动 Core 并等待全部组件激活，失败时输出本次运行的日志。
func boot(t *testing.T, s setup) *bot {
	t.Helper()

	// 1. 首次启动写入设置，同目录重启沿用已有文件。
	b := &bot{t: t, dir: s.dir, platform: &loopPlatform{onSend: s.onSend}}
	if b.dir == "" {
		b.dir = t.TempDir()
		settings := map[string]any{"base_url": "http://127.0.0.1",
			"adapters": map[string]any{loopAdapterID: map[string]any{"package": loopPackageID, "instances": map[string]any{loopInstance: map[string]any{}}}}}
		for name, value := range s.settings {
			settings[name] = value
		}
		writeJSON(t, filepath.Join(b.dir, "core_config.json"), settings)
	}

	// 2. 测试桥接发布实际监听地址，并在需要时替换调度时钟。
	bridge := &inproc.Harness{}
	if s.clock != nil {
		bridge.Now = s.clock.Now
		bridge.AfterFunc = func(d time.Duration, f func()) inproc.Timer { return s.clock.AfterFunc(d, f) }
		bridge.NewTimer = func(d time.Duration) inproc.Timer { return s.clock.NewTimer(d) }
	}
	unregister := inproc.RegisterHarness(b.dir, bridge)

	// 3. 经生产入口启动；清理时先停 Core，再还原进程级日志。
	listen := "127.0.0.1:0"
	var logs lockedBuffer
	options := app.Options{DataDir: b.dir, Listen: &listen, Args: append([]string{"STOP_DRAIN=50ms"}, s.args...), Stdio: s.stdio, RestartSupported: s.restart, ConsoleOutput: &logs}
	options.Components = append(options.Components, b.platform.component().Resolve)
	for _, component := range s.components {
		options.Components = append(options.Components, component.Resolve)
	}
	if s.webUI != nil {
		options.WebUIs = append(options.WebUIs, s.webUI)
	}
	previous := slog.Default()
	ctx, cancel := context.WithCancel(context.Background())
	core, err := app.Start(ctx, options)
	b.stop = sync.OnceFunc(func() {
		cancel()
		if core != nil {
			if err := core.Wait(); err != nil {
				t.Errorf("stop Core: %v", err)
			}
		}
		unregister()
		slog.SetDefault(previous)
		if t.Failed() {
			t.Logf("Core log:\n%s", logs.String())
		}
	})
	t.Cleanup(b.stop)
	if err != nil {
		t.Fatalf("start Core: %v", err)
	}
	b.Core = core
	b.client = &sdkdebug.Client{URL: bridge.DebugURL, Host: bridge.DebugHost, Token: bridge.DebugToken}
	return b
}

// native 将插件对象装配为同进程组件，manifest 只需补充身份以外的字段。
func native(id string, p *sdk.Plugin, resources componentresources.Resources) development.Component {
	if resources.Manifest == nil {
		resources.Manifest = projectManifest(id, "1.0.0")
	}
	return development.PluginComponent(p).WithResources(componentresources.Binding{Resources: resources})
}

// projectManifest 生成作者侧清单，附加行写在末尾。
func projectManifest(id, version string, lines ...string) []byte {
	return []byte(strings.Join(append([]string{"id: " + id, "name: " + id, "version: " + version, "source: github.com/example/" + id}, lines...), "\n") + "\n")
}

// schemaID 返回 JSON 服务和工具载荷使用的类型全名。
func schemaID[T any]() string {
	value := reflect.TypeFor[T]()
	return value.PkgPath() + "." + value.Name()
}

// request 发送带管理令牌的 HTTP 请求并读完响应；configure 可改写认证等请求头。
func (b *bot) request(method, path string, body io.Reader, configure ...func(*http.Request)) (*http.Response, []byte) {
	b.t.Helper()
	response, raw, err := b.exchange(method, path, body, configure...)
	if err != nil {
		b.t.Fatalf("%s %s: %v", method, path, err)
	}
	return response, raw
}

// exchange 执行 request 的收发并返回错误，可在测试协程以外调用。
func (b *bot) exchange(method, path string, body io.Reader, configure ...func(*http.Request)) (*http.Response, []byte, error) {
	request, err := http.NewRequestWithContext(b.t.Context(), method, b.client.URL+path, body)
	if err != nil {
		return nil, nil, err
	}
	request.Host = b.client.Host
	request.Header.Set("Authorization", "Bearer "+b.client.Token)
	request.Header.Set("Content-Type", "application/json")
	for _, apply := range configure {
		apply(request)
	}
	response, err := http.DefaultTransport.RoundTrip(request) // 不跟随重定向。
	if err != nil {
		return nil, nil, err
	}
	raw, err := io.ReadAll(response.Body)
	return response, raw, errors.Join(err, response.Body.Close())
}

// admin 调用管理 API，核对状态码并返回响应正文。
func (b *bot) admin(method, path string, body any, status int) []byte {
	b.t.Helper()
	var input io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			b.t.Fatal(err)
		}
		input = bytes.NewReader(raw)
	}
	response, raw := b.request(method, path, input)
	if response.StatusCode != status {
		b.t.Fatalf("%s %s = %d %s, want %d", method, path, response.StatusCode, raw, status)
	}
	return raw
}

// read 查询管理 API 并解码 JSON 响应。
func read[T any](b *bot, path string) T {
	b.t.Helper()
	var value T
	raw := b.admin(http.MethodGet, path, nil, http.StatusOK)
	if err := json.Unmarshal(raw, &value); err != nil {
		b.t.Fatalf("decode %s: %v: %s", path, err, raw)
	}
	return value
}

// inject 经回环平台实例投递事件，整条处理链结束或进入等待后返回。
func (b *bot) inject(ev *message.Event) sdkdebug.EventResult {
	b.t.Helper()
	result, err := b.client.Inject(b.t.Context(), ev)
	if err != nil {
		b.t.Fatalf("inject %s: %v", ev.Type, err)
	}
	return result
}

// submit 异步投递事件，用于处理期间还要操作平台或管理 API 的场景。
func (b *bot) submit(ev *message.Event) <-chan sdkdebug.EventResult {
	done := make(chan sdkdebug.EventResult, 1)
	go func() {
		result, err := b.client.Inject(b.t.Context(), ev)
		if err != nil {
			b.t.Errorf("inject %s: %v", ev.Type, err)
		}
		done <- result
	}()
	return done
}

// say 以普通用户身份在默认群聊发送文本。
func (b *bot) say(user, text string) sdkdebug.EventResult {
	b.t.Helper()
	return b.inject(incoming(user, text))
}

// expect 发送文本，要求全部 Handler 成功且回复依次等于 want；没有回复时至少有一个 Handler 执行。
func (b *bot) expect(user, text string, want ...string) {
	b.t.Helper()
	result := b.say(user, text)
	for _, outcome := range result.Outcomes {
		if outcome.Err != nil {
			b.t.Fatalf("%q failed in %s/%s: %v", text, outcome.PluginID, outcome.RouteID, outcome.Err)
		}
	}
	if got := replies(result); !slices.Equal(got, want) || len(want)+len(result.Outcomes) == 0 {
		b.t.Fatalf("%q replies = %q from %d handlers, want %q", text, got, len(result.Outcomes), want)
	}
}

// replies 按平台接收顺序返回一次投递产生的消息文本。
func replies(result sdkdebug.EventResult) []string {
	var texts []string
	for _, reply := range result.Replies {
		texts = append(texts, reply.Chain.Text())
	}
	return texts
}

// eventually 等待条件成立，超过上限时报告 what。
func eventually(t *testing.T, what string, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(waitLimit)
	for !condition() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// receive 等待组件回调送出的值，超过上限时报告 what。
func receive[T any](t *testing.T, what string, values <-chan T) T {
	t.Helper()
	select {
	case value := <-values:
		return value
	case <-time.After(waitLimit):
		t.Fatalf("timed out waiting for %s", what)
		panic("unreachable")
	}
}

// journal 按发生顺序记录组件回调，供测试协程读取。
type journal struct {
	mu      sync.Mutex
	entries []string
}

// add 追加一条记录。
func (j *journal) add(entry string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.entries = append(j.entries, entry)
}

// take 返回并清空已有记录。
func (j *journal) take() []string {
	j.mu.Lock()
	defer j.mu.Unlock()
	entries := j.entries
	j.entries = nil
	return entries
}

// count 返回以 prefix 开头的记录数量。
func (j *journal) count(prefix string) int {
	j.mu.Lock()
	defer j.mu.Unlock()
	n := 0
	for _, entry := range j.entries {
		if strings.HasPrefix(entry, prefix) {
			n++
		}
	}
	return n
}

// lockedBuffer 允许 Core 日志与测试清理并发访问同一缓冲。
type lockedBuffer struct {
	mu     sync.Mutex
	buffer bytes.Buffer
}

// Write 追加一段日志。
func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buffer.Write(p)
}

// String 返回已有日志。
func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buffer.String()
}

// writeJSON 创建父目录并写入 JSON 文件。
func writeJSON(t *testing.T, path string, value any) {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
}
