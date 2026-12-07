package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/AlonaBot/AlonaBot/internal/componentresources"
	"github.com/AlonaBot/AlonaBot/internal/development"
	"github.com/AlonaBot/AlonaBot/sdk"
	sdkadapter "github.com/AlonaBot/AlonaBot/sdk/adapter"
	"github.com/AlonaBot/AlonaBot/sdk/media"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

// anonymous 去掉请求的管理凭证。
func anonymous(r *http.Request) { r.Header.Del("Authorization") }

// get 以浏览器身份读取页面，核对状态码和正文片段。
func (b *bot) get(path string, status int, contains string) http.Header {
	b.t.Helper()
	response, body := b.request(http.MethodGet, path, nil, anonymous)
	if response.StatusCode != status || !strings.Contains(string(body), contains) {
		b.t.Fatalf("GET %s = %d %q, want %d containing %q", path, response.StatusCode, body, status, contains)
	}
	return response.Header
}

// browserOrigin 是设置中 base_url 的来源。
const browserOrigin = "http://127.0.0.1"

// browserSession 是网页登录后保存的会话。
type browserSession struct {
	cookie *http.Cookie
	csrf   string
}

// authorize 用会话 Cookie、来源和 CSRF 令牌替换管理令牌。
func (s browserSession) authorize(r *http.Request) {
	anonymous(r)
	r.AddCookie(s.cookie)
	r.Header.Set("Origin", browserOrigin)
	r.Header.Set("X-Alonabot-CSRF", s.csrf)
}

// postLogin 从指定来源提交管理令牌。
func (b *bot) postLogin(origin string) (*http.Response, []byte) {
	b.t.Helper()
	body, err := json.Marshal(map[string]string{"token": b.client.Token})
	if err != nil {
		b.t.Fatal(err)
	}
	return b.request(http.MethodPost, "/api/auth/login", bytes.NewReader(body), anonymous, func(r *http.Request) { r.Header.Set("Origin", origin) })
}

// login 以网页身份登录，会话只通过 HttpOnly Cookie 下发。
func (b *bot) login() browserSession {
	b.t.Helper()
	response, raw := b.postLogin(browserOrigin)
	var session struct {
		CSRF string `json:"csrf_token"`
	}
	if err := json.Unmarshal(raw, &session); err != nil || response.StatusCode != http.StatusOK || len(response.Cookies()) != 1 || !response.Cookies()[0].HttpOnly {
		b.t.Fatalf("login = %d, cookies %d, decode %v", response.StatusCode, len(response.Cookies()), err)
	}
	return browserSession{cookie: response.Cookies()[0], csrf: session.CSRF}
}

// TestAdminSession 验证浏览器登录后的会话读取、跨站写入保护和退出。
func TestAdminSession(t *testing.T) {
	b := boot(t, setup{})
	b.get("/api/auth/session", http.StatusUnauthorized, "unauthorized")
	b.get("/api/v1/core", http.StatusUnauthorized, "unauthorized")

	// 1. 登录只接受同源请求，并通过 Cookie 建立会话。
	if response, _ := b.postLogin("https://other.example"); response.StatusCode != http.StatusForbidden {
		t.Fatalf("cross-origin login = %d", response.StatusCode)
	}
	session := b.login()
	call := func(method, path, from, csrf, body string, status int) []byte {
		t.Helper()
		response, raw := b.request(method, path, strings.NewReader(body), session.authorize, func(r *http.Request) {
			r.Header.Set("Origin", from)
			r.Header.Set("X-Alonabot-CSRF", csrf)
		})
		if response.StatusCode != status {
			t.Fatalf("%s %s = %d, want %d", method, path, response.StatusCode, status)
		}
		return raw
	}

	// 2. 页面刷新取回同一 CSRF 令牌；写入同时要求来源和令牌。
	var current struct {
		CSRF string `json:"csrf_token"`
	}
	if err := json.Unmarshal(call(http.MethodGet, "/api/auth/session", "", "", "", http.StatusOK), &current); err != nil || current.CSRF != session.csrf {
		t.Fatalf("session changed CSRF token: %v", err)
	}
	const admin = `{"user":"loop:alice"}`
	call(http.MethodPost, "/api/v1/admins/add", browserOrigin, "", admin, http.StatusUnauthorized)
	call(http.MethodPost, "/api/v1/admins/add", "https://other.example", session.csrf, admin, http.StatusUnauthorized)
	call(http.MethodPost, "/api/v1/admins/add", browserOrigin, session.csrf, admin, http.StatusOK)

	// 3. 退出后原 Cookie 立即失效。
	call(http.MethodPost, "/api/auth/logout", browserOrigin, session.csrf, "", http.StatusNoContent)
	call(http.MethodGet, "/api/v1/core", "", "", "", http.StatusUnauthorized)
}

// TestCoreTelemetry 验证各时间窗口都返回本进程的采样。
func TestCoreTelemetry(t *testing.T) {
	b := boot(t, setup{})
	b.get("/api/v1/core/telemetry", http.StatusUnauthorized, "unauthorized")
	b.admin(http.MethodGet, "/api/v1/core/telemetry?window=99h", nil, http.StatusBadRequest)
	for _, query := range []string{"", "?window=5m", "?window=15m", "?window=30m"} {
		report := read[struct {
			Core struct {
				PID int    `json:"pid"`
				RSS uint64 `json:"rss_bytes"`
			} `json:"core"`
			Total struct {
				RSS uint64 `json:"rss_bytes"`
			} `json:"total"`
			History []json.RawMessage `json:"history"`
		}](b, "/api/v1/core/telemetry"+query)
		if report.Core.PID != os.Getpid() || report.Core.RSS == 0 || report.Total.RSS < report.Core.RSS || len(report.History) == 0 {
			t.Fatalf("telemetry%s = %+v", query, report)
		}
	}
}

// TestCoreLifecycle 验证管理 API 发起的重启与停机，以及安装包上传期间对两者的拒绝。
func TestCoreLifecycle(t *testing.T) {
	// wait 等待 Core 自行停止，返回是否要求重启。
	wait := func(b *bot) bool {
		t.Helper()
		done := make(chan error, 1)
		go func() { done <- b.Wait() }()
		if err := receive(t, "Core to stop", done); err != nil {
			t.Fatal(err)
		}
		spec, restart, err := b.RestartSpec()
		if err != nil || restart && (spec.Executable == "" || spec.DataDir != b.dir) {
			t.Fatalf("restart spec = %+v, %v", spec, err)
		}
		return restart
	}
	type capabilities struct {
		CanRestart    bool `json:"can_restart"`
		CanShutdown   bool `json:"can_shutdown"`
		CanSelfUpdate bool `json:"can_self_update"`
	}

	// 1. 调用入口未声明接管重启时只提供停机，且停机须明确确认。
	b := boot(t, setup{})
	if got := read[capabilities](b, "/api/v1/core/lifecycle"); got != (capabilities{CanShutdown: true}) {
		t.Fatalf("capabilities = %+v", got)
	}
	b.admin(http.MethodPost, "/api/v1/core/lifecycle/restart", map[string]any{}, http.StatusPreconditionFailed)
	b.admin(http.MethodPost, "/api/v1/core/lifecycle/shutdown", map[string]any{"confirm": false}, http.StatusBadRequest)
	b.admin(http.MethodPost, "/api/v1/core/lifecycle/shutdown", map[string]any{"confirm": true}, http.StatusAccepted)
	if wait(b) {
		t.Fatal("shutdown requested a restart")
	}

	// 2. 上传未结束时拒绝重启和停机，结束后可以重启。
	b = boot(t, setup{restart: true})
	if got := read[capabilities](b, "/api/v1/core/lifecycle"); got != (capabilities{CanRestart: true, CanShutdown: true}) {
		t.Fatalf("capabilities = %+v", got)
	}
	body, upload := io.Pipe()
	t.Cleanup(func() { _ = upload.Close() }) // 断言失败时先结束上传，再停止 Core。
	uploaded := make(chan error, 1)
	go func() {
		response, raw, err := b.exchange(http.MethodPost, "/api/v1/packages/install", body, func(r *http.Request) { r.Header.Set("Content-Type", "multipart/form-data; boundary=part") })
		if err == nil && response.StatusCode != http.StatusBadRequest {
			err = fmt.Errorf("truncated upload = %d %s", response.StatusCode, raw)
		}
		uploaded <- err
	}()
	eventually(t, "upload to start", func() bool {
		directories, err := filepath.Glob(filepath.Join(b.dir, "staging", "upload-*"))
		return err == nil && len(directories) == 1
	})
	b.admin(http.MethodPost, "/api/v1/core/lifecycle/restart", map[string]any{}, http.StatusConflict)
	b.admin(http.MethodPost, "/api/v1/core/lifecycle/shutdown", map[string]any{"confirm": true}, http.StatusConflict)
	_ = upload.Close()
	if err := receive(t, "upload to end", uploaded); err != nil {
		t.Fatal(err)
	}
	b.admin(http.MethodPost, "/api/v1/core/lifecycle/restart", map[string]any{}, http.StatusAccepted)
	if !wait(b) {
		t.Fatal("restart was not requested")
	}
}

// TestWebUI 验证安装的 WebUI、开发期覆盖和组件图标的访问规则。
func TestWebUI(t *testing.T) {
	b := boot(t, setup{})
	b.get("/", http.StatusServiceUnavailable, "alonabot install")

	// 1. 启用后提供静态文件和单页路由，其他入口的保留路径不受同名文件影响。
	const id = "ui"
	b.install(id, writePackage(t, map[string][]byte{
		"plugin.yaml": projectManifest(id, "1.0.0", "manifest_version: 1", "role: webui", "assets: public", "admin_api_min_major: 1", "admin_api_max_major: 1", "os: any", "arch: any"),
		"private.txt": []byte("private"), "public/index.html": []byte("installed-ui"), "public/app.js": []byte("installed-app"),
		"public/page/runtime-a1b2.js": []byte("installed-runtime"), "public/api/unknown": []byte("shadow"), "public/plugins/missing/page": []byte("shadow"), "public/media/missing": []byte("shadow"),
	}))
	for _, path := range []string{"/", "/index.html", "/front/route"} {
		b.get(path, http.StatusOK, "installed-ui")
	}
	b.get("/app.js", http.StatusOK, "installed-app")
	if header := b.get("/page/runtime-a1b2.js", http.StatusOK, "installed-runtime"); !strings.Contains(header.Get("Content-Type"), "javascript") {
		t.Fatalf("page runtime headers = %v", header)
	}
	b.get("/page/missing.js", http.StatusNotFound, "")
	b.get("/private.txt", http.StatusNotFound, "")
	for _, path := range []string{"/api/unknown", "/plugins/missing/page", "/media/missing"} {
		if _, body := b.request(http.MethodGet, path, nil); strings.Contains(string(body), "shadow") {
			t.Fatalf("WebUI file replaced %s", path)
		}
	}
	b.packageAction("disable", id, nil)
	b.get("/", http.StatusServiceUnavailable, "alonabot install")
	b.packageAction("enable", id, nil)

	// 2. 组件图标需要管理凭证，SVG 中的脚本不能执行。
	const icon = `<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`
	files := nativeFiles(ledgerID, "1.0.0", "icon: icon.svg")
	files["icon.svg"] = []byte(icon)
	b.admin(http.MethodPost, "/api/v1/packages/install", map[string]any{"Archive": writePackage(t, files), "Confirm": true}, http.StatusOK)
	const iconPath = "/api/v1/packages/" + ledgerID + "/icon"
	b.get(iconPath, http.StatusUnauthorized, "unauthorized")
	response, body := b.request(http.MethodGet, iconPath, nil)
	if response.StatusCode != http.StatusOK || string(body) != icon || response.Header.Get("Content-Type") != "image/svg+xml" || response.Header.Get("X-Content-Type-Options") != "nosniff" ||
		response.Header.Get("Content-Security-Policy") != "sandbox; default-src 'none'; style-src 'unsafe-inline'" {
		t.Fatalf("icon = %d %q %v", response.StatusCode, body, response.Header)
	}

	// 3. 开发期 WebUI 只覆盖本次运行，安装状态保持不变。
	b.stop()
	b = boot(t, setup{dir: b.dir, webUI: fstest.MapFS{"index.html": {Data: []byte("development-ui")}, "page/runtime-a1b2.js": {Data: []byte("development-runtime")}}})
	b.get("/front/route", http.StatusOK, "development-ui")
	b.get("/page/runtime-a1b2.js", http.StatusOK, "development-runtime")
	if installed := b.component(id); !installed.Enabled {
		t.Fatalf("development WebUI changed installed component: %+v", installed)
	}
	b.stop()
	b = boot(t, setup{dir: b.dir})
	b.get("/", http.StatusOK, "installed-ui")
}

// TestMediaURL 验证平台发送期间可凭临时地址读取插件上传的图片，发送结束后地址失效。
func TestMediaURL(t *testing.T) {
	var picture bytes.Buffer
	if err := png.Encode(&picture, image.NewGray(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	p := sdk.NewPlugin()
	p.Command("picture").Handle(func(c *sdk.CommandContext) (message.Content, error) {
		ref, err := media.Upload(c, bytes.NewReader(picture.Bytes()), "image/png")
		if err != nil {
			return nil, err
		}
		return message.Chain{message.Image(ref.Source())}, nil
	})
	addresses, release := make(chan string, 1), make(chan struct{})
	resume := sync.OnceFunc(func() { close(release) })
	b := boot(t, setup{components: []development.Component{native("painter", p, componentresources.Resources{})},
		onSend: func(ctx context.Context, core sdkadapter.Core, chain message.Chain) error {
			segment, ok := chain[0].(message.ImageSegment)
			if !ok {
				return fmt.Errorf("platform received %T", chain[0])
			}
			address, expires, err := core.MediaURL(ctx, segment.Source.MediaRef, "")
			if err != nil || !expires.After(time.Now()) {
				return fmt.Errorf("media URL expires at %s: %w", expires, err)
			}
			addresses <- address
			<-release
			return nil
		}})
	t.Cleanup(resume) // 断言失败时先放行平台发送，再停止 Core。
	done := b.submit(incoming("alice", "/picture"))
	address, err := url.Parse(receive(t, "media URL", addresses))
	if err != nil {
		t.Fatal(err)
	}
	response, body := b.request(http.MethodGet, address.Path, nil, anonymous)
	if response.StatusCode != http.StatusOK || !bytes.Equal(body, picture.Bytes()) || response.Header.Get("Content-Type") != "image/png" || response.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("media = %d %v", response.StatusCode, response.Header)
	}
	resume()
	if result := receive(t, "picture command", done); len(result.Replies) != 1 {
		t.Fatalf("picture result = %+v", result)
	}
	if header := b.get(address.Path, http.StatusNotFound, ""); header.Get("X-Content-Type-Options") != "nosniff" || header.Get("Content-Security-Policy") != "sandbox; default-src 'none'" {
		t.Fatalf("expired media headers = %v", header)
	}
}
