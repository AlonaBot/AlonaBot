package packages_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	"github.com/AlonaBot/AlonaBot/internal/api"
	packageapi "github.com/AlonaBot/AlonaBot/internal/api/packages"
	"github.com/AlonaBot/AlonaBot/internal/core/adminauth"
	components "github.com/AlonaBot/AlonaBot/internal/core/component"
	records "github.com/AlonaBot/AlonaBot/internal/core/component/catalog"
	"github.com/AlonaBot/AlonaBot/internal/core/packages"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/shared/adminapi"
	"github.com/AlonaBot/AlonaBot/internal/shared/concurrent"
)

const pageProject = `id: demo
name: Demo
version: 1.0.0
source: github.com/example/demo
role: plugin
`

// TestPageManifest 固定工程和安装包共用的页面身份、路径和默认入口。
func TestPageManifest(t *testing.T) {
	for _, value := range []string{
		"null",
		"{}",
		"{dir: ui, items: []}",
		"{dir: ../ui, items: [{id: a, title: A}]}",
		"{dir: ui, items: [{id: a, title: A}, {id: a, title: B}]}",
		"{dir: ui, items: [{id: ../a, title: A}]}",
		"{dir: ui, items: [{id: a, title: ' '}]}",
		"{dir: ui, items: [{id: a, title: A, entry: /home}]}",
		`{dir: ui, items: [{id: a, title: A, icon: ..\x}]}`,
		"{dir: ui, items: [{id: a, title: A, icon: ../x}]}",
	} {
		if _, err := manifest.ParseProject([]byte(pageProject + "pages: " + value)); err == nil {
			t.Errorf("accepted pages: %s", value)
		}
	}
	parsed, err := manifest.ParseProject([]byte(pageProject + "pages: {dir: ui, items: [{id: home, title: Home}]}"))
	if err != nil {
		t.Fatal(err)
	}
	if got := parsed.Manifest.Pages.Items[0].Entry; got != "index.html" {
		t.Fatal(got)
	}
}

// TestInstalledPages 在无组件进程的休眠状态下验证页面授权、隔离和代次失效。
func TestInstalledPages(t *testing.T) {
	// 1. 装配真实安装记录、文件和管理会话，组件替身只支持读取状态。
	ctx := t.Context()
	dir := t.TempDir()
	store, err := state.Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { check(store.Close()) })
	digest := make([]byte, 32)
	root := filepath.Join(dir, "packages")
	pkg := filepath.Join(root, "demo", packages.DirectoryName("1.0.0", digest))
	for name, content := range map[string]string{"plugin.yaml": pageProject + `manifest_version: 1
os: linux
arch: amd64
entrypoint: demo
protocol_min_major: 3
protocol_max_major: 3
required_capabilities: []
pages: {dir: ui, items: [{id: home, title: Home, icon: icons/a.svg}]}
`, "ui/index.html": "<h1>Home</h1>", "ui/icons/a.svg": "<svg/>", "ui/app.js": "alert(1)", "i18n/zh-CN.json": `{"pages":{"home":"主页"}}`} {
		file := filepath.Join(pkg, name)
		check(os.MkdirAll(filepath.Dir(file), 0700))
		check(os.WriteFile(file, []byte(content), 0600))
	}
	check(os.Symlink("../i18n", filepath.Join(pkg, "ui/link")))
	check(store.Component.AddInstall(ctx, component.Install{PluginID: "demo", Role: component.RolePlugin, Version: "1.0.0", Source: "github.com/example/demo", Entrypoint: "demo", BuildDigest: digest}))
	check(store.Component.SetEnabled(ctx, "demo", true))
	check(store.Component.SetRuntimeStatus(ctx, "demo", component.RuntimeStatus{State: component.RuntimeSuspended}))
	credential, err := adminauth.InitToken(ctx, store.Admin, dir)
	check(err)
	auth := adminauth.New(store.Admin, time.Now, &url.URL{Scheme: "http", Host: "localhost"}, dir)
	mux := http.NewServeMux()
	auth.Routes(mux)
	loginSession := func() *http.Cookie {
		login := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(fmt.Sprintf(`{"token":%q}`, credential)))
		login.Header.Set("Content-Type", "application/json")
		login.Header.Set("Origin", "http://localhost")
		response := httptest.NewRecorder()
		mux.ServeHTTP(response, login)
		if response.Code != 200 {
			t.Fatal(response.Body.String())
		}
		return response.Result().Cookies()[0]
	}
	cookie := loginSession()
	reader := &records.Reader{Records: store.Component, PackageDir: root}
	locks := &concurrent.KeyedLock[string]{}
	inventory := &components.Inventory{State: func(string) string { return "" }, Catalog: reader, Locks: locks}
	endpoints := &packageapi.Handler{Store: store, PackageDir: root, Inventory: inventory, Catalog: reader, Locks: locks}
	handler := (&api.Routes{Packages: endpoints}).Handler(auth)
	get := func(target string, session bool, dest string, status int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, target, nil)
		if session {
			r.AddCookie(cookie)
		}
		r.Header.Set("Sec-Fetch-Dest", dest)
		r.Header.Set("Accept-Language", "zh-CN")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s: %d %s", target, w.Code, w.Body.String())
		}
		return w
	}

	// 2. 直接打开与沙箱加载共用发布地址。目录、越界和链接均拒绝。
	var list []adminapi.Package
	check(json.Unmarshal(get("/api/v1/packages", true, "", 200).Body.Bytes(), &list))
	if len(list) != 1 || len(list[0].Pages) != 1 {
		t.Fatalf("packages: %+v", list)
	}
	p := list[0].Pages[0]
	if p.ID != "home" || p.Title != "主页" || p.ComponentID != "demo" {
		t.Fatal(p)
	}
	base := strings.TrimSuffix(p.Entry, "index.html")
	get(p.Entry, false, "document", 401)
	get(p.Entry, false, "empty", 401)
	bearer := httptest.NewRequest(http.MethodGet, p.Entry, nil)
	bearer.Header.Set("Authorization", "Bearer "+credential)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, bearer)
	if response.Code != 200 {
		t.Fatal(response.Code)
	}
	for target, kind := range map[string]string{p.Entry: "text/html", p.Icon: "image/svg+xml"} {
		h := get(target, true, "document", 200).Header()
		if !strings.HasPrefix(h.Get("Content-Type"), kind) || !strings.HasPrefix(h.Get("Content-Security-Policy"), "sandbox ") || h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Access-Control-Allow-Origin") != "*" {
			t.Fatal(h)
		}
	}
	get(base+"app.js", false, "script", 200)
	get(base+"app.js", false, "", 401)
	get(strings.Replace(base, "/demo/", "/other/", 1)+"app.js", false, "script", 404)
	check(store.Admin.DeleteSession(ctx, cookie.Value))
	get(base+"app.js", false, "script", 404)
	cookie = loginSession()
	check(json.Unmarshal(get("/api/v1/packages", true, "", 200).Body.Bytes(), &list))
	p = list[0].Pages[0]
	base = strings.TrimSuffix(p.Entry, "index.html")
	for _, name := range []string{"", "icons", "missing", "../plugin.yaml", "%2e%2e/plugin.yaml", "link/zh-CN.json"} {
		get(base+name, true, "", 404)
	}
	status, err := store.Component.RuntimeStatus(ctx, "demo")
	check(err)
	if status.State != component.RuntimeSuspended {
		t.Fatal(status)
	}
	translation := filepath.Join(pkg, "i18n/zh-CN.json")
	check(os.WriteFile(translation, []byte("{"), 0600))
	check(json.Unmarshal(get("/api/v1/packages", true, "", 200).Body.Bytes(), &list))
	if len(list) != 1 || list[0].Pages[0].Title != "Home" {
		t.Fatalf("damaged translations: %+v", list)
	}

	// 3. 停用立即撤下列表和文件，重新启用后替换程序使旧地址失效。
	check(store.Component.SetEnabled(ctx, "demo", false))
	get(p.Entry, true, "", 404)
	get(base+"app.js", false, "script", 404)
	list, err = inventory.List(ctx)
	check(err)
	if len(list[0].Pages) != 0 {
		t.Fatal(list)
	}
	check(store.Component.SetEnabled(ctx, "demo", true))
	digest[0] = 1
	check(os.Rename(pkg, filepath.Join(root, "demo", packages.DirectoryName("1.0.0", digest))))
	check(store.Component.ReplaceProgram(ctx, "demo", "1.0.0", "demo", "", digest))
	get(p.Entry, true, "", 404)
	list, err = inventory.List(ctx)
	check(err)
	get(list[0].Pages[0].Entry, true, "", 200)
	check(store.Uninstall(ctx, "demo", false, false))
	get(list[0].Pages[0].Entry, true, "", 404)
	list, err = inventory.List(ctx)
	check(err)
	for _, item := range list {
		if len(item.Pages) != 0 {
			t.Fatal(item)
		}
	}
}
