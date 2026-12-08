package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"runtime/debug"
	"strings"
	"sync"
	"testing"

	"github.com/AlonaBot/AlonaBot/embedded"
	"github.com/AlonaBot/AlonaBot/internal/app"
	"github.com/AlonaBot/AlonaBot/internal/componentresources"
	"github.com/AlonaBot/AlonaBot/internal/core/runtime"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"

	"github.com/AlonaBot/AlonaBot/internal/development"
	"github.com/AlonaBot/AlonaBot/internal/inproc"
	"github.com/AlonaBot/AlonaBot/sdk"
	sdkadapter "github.com/AlonaBot/AlonaBot/sdk/adapter"
	sdkdebug "github.com/AlonaBot/AlonaBot/sdk/debug"
	"github.com/AlonaBot/AlonaBot/sdk/event"

	"github.com/AlonaBot/AlonaBot/sdk/media"
	"github.com/AlonaBot/AlonaBot/sdk/message"
	"github.com/AlonaBot/AlonaBot/sdk/web"
)

const mountedPlugin = "embedded_probe"
const mountedMedia = "media from the mounted Core"

type mountedPlatform struct{ *loopPlatform }

// RegisterHTTP 提供一个自行验证平台 token 的模拟回调。
func (*mountedPlatform) RegisterHTTP(routes web.Registrar) {
	routes.HTTP(http.MethodPost, "/callback").Auth(web.AuthPlatformToken).Handle(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer platform-token" {
			http.Error(w, "invalid platform token", http.StatusUnauthorized)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	routes.HTTP(http.MethodGet, "/socket").Auth(web.AuthPlatformToken).Handle(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer platform-token" {
			http.Error(w, "invalid platform token", http.StatusUnauthorized)
			return
		}
		conn, buffers, err := http.NewResponseController(w).Hijack()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		if _, err := io.WriteString(buffers, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n"); err != nil {
			return
		}
		if err := buffers.Flush(); err != nil {
			return
		}
		_, _ = io.Copy(conn, buffers)
	}))
}

type mountedCore struct {
	core    *app.Core
	cancel  context.CancelFunc
	handler http.Handler
	debug   *sdkdebug.Client
	dir     string
	file    string
	prefix  string
	plugin  *sdk.Plugin
	entered <-chan struct{}
	release func()
	media   <-chan string
	adapter *mountedPlatform
}

// TestEmbeddedCores 经真实 Session 和宿主前缀验证两个 Core 的配置、媒体、认证和停机隔离。
func TestEmbeddedCores(t *testing.T) {
	occupied, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = occupied.Close() }()
	logger, environment := slog.Default(), os.Environ()
	memory := debug.SetMemoryLimit(-1)
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}

	// 1. 两个 Core 跑同名插件与平台账号，代码配置覆盖各自的文件。
	first := startMountedCore(t, occupied.Addr().String(), "/first", false)
	second := startMountedCore(t, occupied.Addr().String(), "/second", true)
	if _, err := embedded.New().Plugin(first.plugin).Start(t.Context()); err == nil || !strings.Contains(err.Error(), "already registered with a Core") {
		t.Fatalf("shared plugin registration = %v", err)
	}
	if cwd, err := os.Getwd(); err != nil || cwd != wd || logger != slog.Default() || !reflect.DeepEqual(environment, os.Environ()) || memory != debug.SetMemoryLimit(-1) {
		t.Fatalf("host state changed: cwd=%q error=%v", cwd, err)
	}
	for _, core := range []mountedCore{first, second} {
		r := mountedRequest(core, http.MethodGet, "/plugins/"+mountedPlugin+"/state")
		r.Header.Set("Cookie", "host=private")
		w := httptest.NewRecorder()
		core.handler.ServeHTTP(w, r)
		if w.Code != http.StatusOK || w.Body.String() != core.prefix+"!|" || w.Header().Get("Set-Cookie") != "" {
			t.Fatalf("mounted state %s = %d %q %v", core.prefix, w.Code, w.Body.String(), w.Header())
		}
		r = mountedRequest(core, http.MethodGet, "/plugins/"+mountedPlugin+"/redirect")
		w = httptest.NewRecorder()
		core.handler.ServeHTTP(w, r)
		if got := w.Header().Get("Location"); w.Code != http.StatusFound || got != core.prefix+"/plugins/"+mountedPlugin+"/state?from=redirect" {
			t.Fatalf("mounted redirect = %d %q", w.Code, got)
		}
		r = mountedRequest(core, http.MethodPost, "/plugins/"+loopPackageID+"/callback")
		r.Header.Set("Authorization", "Bearer platform-token")
		w = httptest.NewRecorder()
		core.handler.ServeHTTP(w, r)
		if w.Code != http.StatusNoContent {
			t.Fatalf("callback = %d %s", w.Code, w.Body.String())
		}
		if raw, err := os.ReadFile(filepath.Join(core.dir, "core_config.json")); err != nil || string(raw) != core.file {
			t.Fatalf("core settings changed: %s (%v)", raw, err)
		}
		if _, err := os.Stat(filepath.Join(core.dir, "logs")); !os.IsNotExist(err) {
			t.Fatalf("logs directory exists: %v", err)
		}
	}
	if err := second.core.ReloadSettings(t.Context()); err != nil {
		t.Fatal(err)
	}

	// 2. 管理 Cookie 对独立端口有效，宿主挂载一律拒绝私有页面。
	admin := &bot{t: t, client: second.debug}
	admin.admin(http.MethodPost, "/api/v2/admins/add", map[string]string{"user": "loop:file-admin"}, http.StatusOK)
	admins := admin.admin(http.MethodGet, "/api/v2/admins", nil, http.StatusOK)
	if !strings.Contains(string(admins), "loop:code-admin") {
		t.Fatalf("missing runtime admin: %s", admins)
	}
	raw, err := os.ReadFile(filepath.Join(second.dir, "core_config.json"))
	if err != nil || strings.Contains(string(raw), "loop:code-admin") || strings.Contains(string(raw), second.prefix) {
		t.Fatalf("code settings were written to disk: %s (%v)", raw, err)
	}
	session := admin.login()
	if response, body := admin.request(http.MethodGet, "/plugins/"+mountedPlugin+"/private", nil, session.authorize); response.StatusCode != http.StatusNoContent {
		t.Fatalf("management private route = %d %q", response.StatusCode, body)
	}
	r := mountedRequest(second, http.MethodGet, "/plugins/"+mountedPlugin+"/private")
	session.authorize(r)
	w := httptest.NewRecorder()
	second.handler.ServeHTTP(w, r)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("mounted private route = %d", w.Code)
	}
	r = mountedRequest(second, http.MethodGet, "/api/v2/core")
	w = httptest.NewRecorder()
	second.handler.ServeHTTP(w, r)
	if w.Code != http.StatusNotFound {
		t.Fatalf("mounted management route = %d", w.Code)
	}

	// 3. 模拟平台调用产生媒体链接，宿主按相同前缀取件。
	if _, err := first.adapter.core.Deliver(t.Context(), incoming("alice", "picture"), nil); err != nil {
		t.Fatal(err)
	}
	address, err := url.Parse(receive(t, "mounted media URL", first.media))
	if err != nil || !strings.HasPrefix(address.Path, first.prefix+"/media/") {
		t.Fatalf("mounted media URL = %v %v", address, err)
	}
	w = httptest.NewRecorder()
	first.handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, address.String(), nil))
	if w.Code != http.StatusOK || w.Body.String() != mountedMedia {
		t.Fatalf("mounted media = %d %q", w.Code, w.Body.String())
	}
	first.release()

	// 4. 宿主取消后拒绝新请求，已经进入插件的请求完成后 Wait 才返回。
	socket := openMountedSocket(t, second)
	inflight := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		w := httptest.NewRecorder()
		second.handler.ServeHTTP(w, mountedRequest(second, http.MethodGet, "/plugins/"+mountedPlugin+"/slow"))
		inflight <- w
	}()
	receive(t, "request entered component", second.entered)
	stopped := make(chan error, 1)
	second.cancel()
	go func() { stopped <- second.core.Wait() }()
	eventually(t, "mounted handler stopped", func() bool {
		w := httptest.NewRecorder()
		second.handler.ServeHTTP(w, mountedRequest(second, http.MethodGet, "/plugins/"+mountedPlugin+"/state"))
		return w.Code == http.StatusServiceUnavailable
	})
	select {
	case err := <-stopped:
		t.Fatalf("Core stopped before its accepted request: %v", err)
	default:
	}
	second.release()
	if response := receive(t, "drained mounted request", inflight); response.Code != http.StatusNoContent {
		t.Fatalf("drained request = %d", response.Code)
	}
	if err := receive(t, "stopped Core", stopped); err != nil {
		t.Fatal(err)
	}
	if _, err := socket.Read(make([]byte, 1)); err != io.EOF {
		t.Fatalf("mounted upgraded connection did not close: %v", err)
	}
	w = httptest.NewRecorder()
	first.handler.ServeHTTP(w, mountedRequest(first, http.MethodGet, "/plugins/"+mountedPlugin+"/state"))
	if w.Code != http.StatusOK || w.Body.String() != "/first!|" {
		t.Fatalf("other Core changed after stop: %d %q", w.Code, w.Body.String())
	}
}

// TestEmbeddedTemporaryData 验证临时目录在启动失败和正常停止后归还。
func TestEmbeddedTemporaryData(t *testing.T) {
	root := t.TempDir()
	t.Setenv("TMPDIR", root)
	t.Setenv("TMP", root)
	t.Setenv("TEMP", root)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	_, err := embedded.New().Admin("invalid").BaseURL("file:///bot").
		Instance("missing", "same", nil).Instance("missing", "same", nil).
		Console().LogLevel(slog.LevelDebug).LogFormat("json").Start(ctx)
	for _, problem := range []string{"invalid admin", "BaseURL", "duplicate adapter instance", "is not registered in code", "Console requires Run", "LogLevel requires Run", "LogFormat requires Run"} {
		if err == nil || !strings.Contains(err.Error(), problem) {
			t.Fatalf("validation result missing %q: %v", problem, err)
		}
	}
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 0 {
		t.Fatalf("temporary data after failed Start: %v (%v)", entries, err)
	}

	core, err := embedded.New().Start(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cancel(); _ = core.Wait() })
	entries, err = os.ReadDir(root)
	if err != nil || len(entries) != 1 {
		t.Fatalf("temporary data while running: %v (%v)", entries, err)
	}
	if _, err := os.Stat(filepath.Join(root, entries[0].Name(), "core_config.json")); !os.IsNotExist(err) {
		t.Fatalf("Start created core_config.json: %v", err)
	}
	cancel()
	if err := core.Wait(); err != nil {
		t.Fatal(err)
	}
	entries, err = os.ReadDir(root)
	if err != nil || len(entries) != 0 {
		t.Fatalf("temporary data after Wait: %v (%v)", entries, err)
	}
}

// openMountedSocket 建立穿过宿主前缀的真实 HTTP 升级连接，并验证双向传输。
func openMountedSocket(t *testing.T, core mountedCore) io.ReadWriteCloser {
	t.Helper()
	server := httptest.NewServer(core.handler)
	t.Cleanup(server.Close)
	ctx, cancel := context.WithTimeout(t.Context(), waitLimit)
	t.Cleanup(cancel)
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+core.prefix+"/plugins/"+loopPackageID+"/socket", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer platform-token")
	request.Header.Set("Connection", "Upgrade")
	request.Header.Set("Upgrade", "websocket")
	response, err := server.Client().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = response.Body.Close() })
	socket, ok := response.Body.(io.ReadWriteCloser)
	if response.StatusCode != http.StatusSwitchingProtocols || !ok {
		t.Fatalf("mounted websocket upgrade = %d (%T)", response.StatusCode, response.Body)
	}
	const ping = "ping"
	if _, err := io.WriteString(socket, ping); err != nil {
		t.Fatal(err)
	}
	probe := make([]byte, len(ping))
	if _, err := io.ReadFull(socket, probe); err != nil || string(probe) != ping {
		t.Fatalf("mounted upgrade echo = %q (%v)", probe, err)
	}
	return socket
}

// mountedRequest 发起已经带宿主路径前缀的请求。
func mountedRequest(core mountedCore, method, path string) *http.Request {
	return httptest.NewRequest(method, browserOrigin+core.prefix+path, nil)
}

// startMountedCore 用显式构建资源启动模拟平台和带前缀路由的插件。
func startMountedCore(t *testing.T, occupied, prefix string, management bool) mountedCore {
	t.Helper()
	dir := t.TempDir()
	file := fmt.Sprintf(`{"listen":%q,"proxy":"http://127.0.0.1:16923","log":{"file":{"enabled":true}}}`, occupied)
	if err := os.WriteFile(filepath.Join(dir, "core_config.json"), []byte(file), 0o600); err != nil {
		t.Fatal(err)
	}

	entered, released, mediaAddress := make(chan struct{}), make(chan struct{}), make(chan string, 1)
	release := sync.OnceFunc(func() { close(released) })
	platform := &mountedPlatform{&loopPlatform{onSend: func(ctx context.Context, core sdkadapter.Core, chain message.Chain) error {
		address, _, err := core.MediaURL(ctx, chain[0].(message.ImageSegment).Source.MediaRef, "")
		if err != nil {
			return err
		}
		mediaAddress <- address
		<-released
		return nil
	}}}

	plugin := sdk.NewPlugin()
	plugin.HTTP(http.MethodGet, "/state").Auth(web.AuthStatic).Handle(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "plugin", Value: "private", Path: "/"})
		_, _ = fmt.Fprint(w, plugin.Config().String("greeting")+plugin.Config().String("suffix")+"|"+r.Header.Get("Cookie"))
	}))
	plugin.HTTP(http.MethodGet, "/redirect").Auth(web.AuthStatic).Handle(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/state?from=redirect", http.StatusFound)
	}))
	plugin.HTTP(http.MethodGet, "/private").Handle(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	plugin.HTTP(http.MethodGet, "/slow").Auth(web.AuthStatic).Handle(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(entered)
		<-released
		w.WriteHeader(http.StatusNoContent)
	}))
	plugin.OnMessage().Filter(event.MessageFilter{WakeWordsConfig: "words"}).Handle(func(c *sdk.MessageContext) error {
		ref, err := media.Upload(c, strings.NewReader(mountedMedia), "image/png")
		if err != nil {
			return err
		}
		_, err = c.Send(message.Chain{message.Image(ref.Source())})
		return err
	})

	source := development.AdapterComponent(platform).WithResources(componentresources.Binding{Resources: componentresources.Resources{
		Manifest: projectManifest(loopPackageID, "1.0.0", "role: adapter", "adapter_id: "+loopAdapterID), AdapterConfigSchema: []byte("{}"),
	}})
	probe := native(mountedPlugin, plugin, componentresources.Resources{
		ConfigSchema: []byte(`{"greeting":{"type":"string","default":"file"},"suffix":{"type":"string","default":"!"},"words":{"type":"list"}}`),
	})
	options := app.Options{Embedded: true, DataDir: dir, Args: []string{"CORE_MEMORY_SOFT_LIMIT=128MiB"},
		Components: []runtime.DevelopmentSource{source.Resolve, probe.Resolve}, Owners: []any{plugin, platform},
		RuntimeAdmins: []settings.Admin{{AdapterID: loopAdapterID, UserID: "code-admin"}},
		Settings:      settings.Overrides{BaseURL: browserOrigin + prefix, Instances: []settings.InstanceOverride{{Platform: loopAdapterID, ID: loopInstance, Config: json.RawMessage(`{}`)}}},
		PluginConfigs: map[string]json.RawMessage{mountedPlugin: json.RawMessage(fmt.Sprintf(`{"greeting":%q,"words":["picture"]}`, prefix))},
	}
	bridge := &inproc.Harness{}
	unregister := inproc.RegisterHarness(dir, bridge)
	if management {
		listen := "127.0.0.1:0"
		options.Listen = &listen
	}
	ctx, cancel := context.WithCancel(t.Context())
	core, err := app.Start(ctx, options)
	t.Cleanup(func() {
		release()
		cancel()
		if core != nil {
			if err := core.Wait(); err != nil {
				t.Error(err)
			}
		}
		unregister()
	})
	if err != nil {
		t.Fatal(err)
	}
	return mountedCore{core: core, cancel: cancel, handler: http.StripPrefix(prefix, core.Handler()), prefix: prefix, dir: dir, file: file, plugin: plugin,
		entered: entered, release: release, media: mediaAddress, adapter: platform, debug: &sdkdebug.Client{URL: bridge.DebugURL, Host: bridge.DebugHost, Token: bridge.DebugToken}}
}
