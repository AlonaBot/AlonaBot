//go:build unix

package app

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"debug/buildinfo"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	contractmanifest "github.com/AlonaBot/AlonaBot/contracts/manifest"
	"github.com/AlonaBot/AlonaBot/internal/core/adminauth"
	"github.com/AlonaBot/AlonaBot/internal/core/manage"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"
	"github.com/AlonaBot/AlonaBot/internal/core/telemetry"
)

// TestWebUIComponents 经真实 Core 的公开监听器验证 WebUI 资源与管理 API。
func TestWebUIComponents(t *testing.T) {
	parent := t
	h := newWebUIHarness(t)
	h.start(nil)
	h.expect("GET", "/", nil, false, 503, "alonabot install")
	h.expect("GET", "/api/v1/packages", nil, false, 401, "unauthorized")
	h.expect("GET", "/api/v1/packages", nil, true, 200, "[]")

	h.expect("GET", "/api/v1/core/telemetry", nil, false, http.StatusUnauthorized, "unauthorized")
	h.expect("GET", "/api/v1/core/telemetry?window=99h", nil, true, http.StatusBadRequest, "invalid window")

	t.Run("TestCoreTelemetryEndpoint", func(t *testing.T) {
		h.t = t
		defer func() { h.t = parent }()
		testCoreTelemetryEndpoint(t, h)
	})

	t.Run("installed-static-and-routing", func(t *testing.T) {
		h.t = t
		defer func() { h.t = parent }()
		h.install("ui", "webui", "", 1, false)
		h.expect("GET", "/", nil, false, 503, "alonabot install")
		h.action("enable", "ui", 200)
		for _, route := range []string{"/", "/index.html", "/front/route"} {
			h.expect("GET", route, nil, false, 200, "installed-ui")
		}
		h.expect("GET", "/app.js", nil, false, 200, "static-asset")
		for _, resource := range []struct{ name, mime string }{{"runtime-a1b2.js", "javascript"}, {"theme-a1b2.css", "text/css"}, {"widgets-a1b2.js", "javascript"}} {
			response, _ := h.expect("GET", "/page/"+resource.name, nil, false, 200, "installed-"+resource.name)
			if !strings.Contains(response.Header.Get("Content-Type"), resource.mime) {
				t.Fatalf("resource %s has type %s", resource.name, response.Header.Get("Content-Type"))
			}
		}
		h.expect("GET", "/page/missing.js", nil, false, 404, "")
		h.action("disable", "ui", 200)
		h.expect("GET", "/", nil, false, 503, "alonabot install")
		h.action("enable", "ui", 200)
	})

	t.Run("authenticated-declared-icons", func(t *testing.T) {
		h.t = t
		defer func() { h.t = parent }()
		for _, tc := range []struct{ ext, mime string }{{"svg", "image/svg+xml"}, {"png", "image/png"}, {"webp", "image/webp"}} {
			id := "icon_" + tc.ext
			h.install(id, "plugin", "icon."+tc.ext, 1, false)
			route := "/api/v1/packages/" + id + "/icon"
			h.expect("GET", route, nil, false, 401, "unauthorized")
			response, body := h.expect("GET", route, nil, true, 200, "")
			if string(body) != webUIIcon(tc.ext) {
				t.Fatalf("icon bytes = %q", body)
			}
			if response.Header.Get("Content-Type") != tc.mime || response.Header.Get("Content-Security-Policy") != "sandbox; default-src 'none'; style-src 'unsafe-inline'" || response.Header.Get("X-Content-Type-Options") != "nosniff" {
				t.Fatalf("icon headers = %v", response.Header)
			}
		}
	})

	t.Run("development-override-through-start", func(t *testing.T) {
		h.t = t
		defer func() { h.t = parent }()
		h.stop()
		h.start(fstest.MapFS{"index.html": {Data: []byte("development-ui")}, "app.js": {Data: []byte("development-asset")}, "page/runtime-a1b2.js": {Data: []byte("development-runtime-a1b2.js")}})
		h.expect("GET", "/", nil, false, 200, "development-ui")
		h.expect("GET", "/front/route", nil, false, 200, "development-ui")
		h.expect("GET", "/app.js", nil, false, 200, "development-asset")
		h.expect("GET", "/page/runtime-a1b2.js", nil, false, 200, "development-runtime-a1b2.js")
		h.expect("GET", "/api/v1/packages", nil, true, 200, "ui")
		installs, err := h.core.store.Installs(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		for _, in := range installs {
			if in.Source == "dev" {
				t.Fatalf("development WebUI wrote installation: %+v", in)
			}
		}
		enabled, err := h.core.store.Enabled(context.Background(), "ui")
		if err != nil || !enabled {
			t.Fatalf("override changed enabled: %v %v", enabled, err)
		}
		h.stop()
		h.start(nil)
		h.expect("GET", "/", nil, false, 200, "installed-ui")
		h.expect("GET", "/page/runtime-a1b2.js", nil, false, 200, "installed-runtime-a1b2.js")
	})
}

// testCoreTelemetryEndpoint 核对默认与各合法窗口返回的进程采样及历史数据。
func testCoreTelemetryEndpoint(t *testing.T, h *webUIHarness) {
	t.Helper()
	for _, query := range []string{"", "?window=5m", "?window=15m", "?window=30m"} {
		_, body := h.expect("GET", "/api/v1/core/telemetry"+query, nil, true, http.StatusOK, `"host_normalized_percent"`)
		var report telemetry.Report
		if err := json.Unmarshal(body, &report); err != nil {
			t.Fatalf("unmarshal telemetry(%q): %v\nbody=%s", query, err, body)
		}
		if report.Core.PID != os.Getpid() {
			t.Fatalf("got core pid=%d, want %d", report.Core.PID, os.Getpid())
		}
		if _, err := time.Parse(time.RFC3339, report.Core.StartedAt); err != nil {
			t.Fatalf("invalid core.started_at=%q: %v", report.Core.StartedAt, err)
		}
		if report.Host.CPUCores <= 0 || report.Core.RSSBytes == 0 || report.Total.RSSBytes < report.Core.RSSBytes {
			t.Fatalf("unexpected telemetry metrics: host=%+v core=%+v total=%+v", report.Host, report.Core, report.Total)
		}
		if len(report.History) == 0 {
			t.Fatalf("expected at least one history sample for query %q", query)
		}
		if report.Components == nil {
			t.Fatalf("expected non-nil components array for query %q, body=%s", query, body)
		}
	}
}

type webUIHarness struct {
	t                  *testing.T
	dir, token, origin string
	core               *Core
	cancel             context.CancelFunc
	client             *http.Client
}

// newWebUIHarness 初始化 WebUI 集成测试的独立数据目录。
func newWebUIHarness(t *testing.T) *webUIHarness {
	t.Helper()
	previous := slog.Default()
	t.Cleanup(func() { slog.SetDefault(previous) })
	h := &webUIHarness{t: t, dir: t.TempDir(), origin: "http://127.0.0.1", client: &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	if err := os.WriteFile(filepath.Join(h.dir, settings.FileName), []byte(`{"listen":"127.0.0.1:0","base_url":"`+h.origin+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.stop)
	return h
}

// start 启动真实 Core，并读取管理请求需要的地址与凭据。
func (h *webUIHarness) start(fsys fs.FS) {
	h.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	opts := Options{DataDir: h.dir}
	if fsys != nil {
		opts.WebUIs = append(opts.WebUIs, fsys)
	}
	core, err := Start(ctx, opts)
	if err != nil {
		cancel()
		h.t.Fatal(err)
	}
	h.core, h.cancel = core, cancel
	if h.token == "" {
		raw, err := os.ReadFile(filepath.Join(h.dir, adminauth.FirstTokenFile))
		if err != nil {
			h.t.Fatal(err)
		}
		h.token = strings.TrimSpace(string(raw))
	}
}

// stop 停止当前测试 Core 并等待资源回收。
func (h *webUIHarness) stop() {
	if h.cancel == nil {
		return
	}
	h.cancel()
	if err := h.core.Wait(); err != nil {
		h.t.Errorf("stop Core: %v", err)
	}
	h.cancel = nil
	h.client.CloseIdleConnections()
}

// expect 向 Core 发送 HTTP 请求，核对状态码与响应内容片段。
func (h *webUIHarness) expect(method, route string, body any, authenticated bool, status int, contains string) (*http.Response, []byte) {
	h.t.Helper()
	var data []byte
	if body != nil {
		var err error
		data, err = json.Marshal(body)
		if err != nil {
			h.t.Fatal(err)
		}
	}
	req, err := http.NewRequest(method, "http://"+h.core.http.Addr+route, bytes.NewReader(data))
	if err != nil {
		h.t.Fatal(err)
	}
	if authenticated {
		req.Header.Set("Authorization", "Bearer "+h.token)
	}
	req.Header.Set("Content-Type", "application/json")
	response, err := h.client.Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	raw, err := io.ReadAll(response.Body)
	closeErr := response.Body.Close()
	if err != nil || closeErr != nil {
		h.t.Fatalf("read response: %v %v", err, closeErr)
	}
	if response.StatusCode != status || !strings.Contains(string(raw), contains) {
		h.t.Fatalf("%s %s = %d %q, want %d containing %q", method, route, response.StatusCode, raw, status, contains)
	}
	return response, raw
}

// action 提交组件管理动作并核对预期结果。
func (h *webUIHarness) action(action, id string, status int) {
	h.t.Helper()
	h.expect("POST", "/api/v1/packages/"+action, map[string]any{"id": id, "confirm": true}, true, status, "")
}

// install 构建测试安装包并通过管理 API 安装。
func (h *webUIHarness) install(id string, role contractmanifest.Role, icon string, major uint32, replace bool) {
	h.t.Helper()
	req := h.bundle(id, role, icon, major)
	req.Replace = replace
	h.expect("POST", "/api/v1/packages/install", req, true, 200, id)
}

// bundle 生成含指定清单、入口与静态资源的测试归档。
func (h *webUIHarness) bundle(id string, role contractmanifest.Role, icon string, major uint32) manage.InstallRequest {
	h.t.Helper()
	platformOS, arch := runtime.GOOS, runtime.GOARCH
	m := fmt.Sprintf("manifest_version: 1\nid: %s\nname: WebUI Fixture\nversion: 1.0.0\nsource: github.com/example/%s\nrole: %s\n", id, id, role)
	if role == contractmanifest.RoleWebUI {
		platformOS, arch = "any", "any"
		m += fmt.Sprintf("assets: public\nadmin_api_min_major: %d\nadmin_api_max_major: %d\n", major, major)
	} else {
		m += "protocol_min_major: 1\nprotocol_max_major: 1\nrequired_capabilities: []\nentrypoint: bin/component\nmigration_mode: none\nprepare_effects: none\n"
	}
	m += fmt.Sprintf("os: %s\narch: %s\n", platformOS, arch)
	files := map[string]string{"plugin.yaml": m, "private.txt": "private-package-file"}
	if role == contractmanifest.RoleWebUI {
		for name, body := range map[string]string{"index.html": "installed-ui", "app.js": "static-asset", "api/unknown": "shadow-api", "internal/auth": "shadow-internal", "plugins/missing/page": "shadow-plugin", "media/missing": "shadow-media"} {
			files["public/"+name] = body
		}
		for _, name := range []string{"runtime-a1b2.js", "theme-a1b2.css", "widgets-a1b2.js"} {
			files["public/page/"+name] = "installed-" + name
		}
	} else {
		binary, err := os.ReadFile(os.Args[0])
		if err != nil {
			h.t.Fatal(err)
		}
		info, err := buildinfo.ReadFile(os.Args[0])
		if err != nil {
			h.t.Fatal(err)
		}
		files["bin/component"] = string(binary)
		files["build-info"] = info.String()
	}
	if icon != "" {
		files["plugin.yaml"] += "icon: " + icon + "\n"
		files[icon] = webUIIcon(strings.TrimPrefix(filepath.Ext(icon), "."))
	}
	var archive bytes.Buffer
	gz := gzip.NewWriter(&archive)
	tw := tar.NewWriter(gz)
	for name, body := range files {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: int64(len(body))}); err != nil {
			h.t.Fatal(err)
		}
		if _, err := io.WriteString(tw, body); err != nil {
			h.t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		h.t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		h.t.Fatal(err)
	}

	name := filepath.Join(h.t.TempDir(), "package.tar.gz")
	if err := os.WriteFile(name, archive.Bytes(), 0o600); err != nil {
		h.t.Fatal(err)
	}
	return manage.InstallRequest{Archive: name, Confirm: true}
}

// webUIIcon 返回指定格式的测试图标内容。
func webUIIcon(ext string) string {
	switch ext {
	case "svg":
		return `<svg xmlns="http://www.w3.org/2000/svg"><script>fetch('/api/v1/admins/add',{method:'POST',body:'{"user":"test:svg"}'})</script></svg>`
	case "png":
		return "\x89PNG\r\n\x1a\nfixture"
	case "webp":
		return "RIFFfixtureWEBP"
	default:
		return "undeclared-format"
	}
}

// manifestPath 解析测试数据目录内组件的已安装清单路径。
func (h *webUIHarness) manifestPath(id string) string {
	h.t.Helper()
	in, err := h.core.store.GetInstall(context.Background(), id)
	if err != nil {
		h.t.Fatal(err)
	}
	return filepath.Join(h.dir, "packages", id, in.Version+"-"+hex.EncodeToString(in.BuildDigest)[:12], "plugin.yaml")
}
