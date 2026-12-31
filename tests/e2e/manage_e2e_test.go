//go:build unix

package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"database/sql"
	"debug/buildinfo"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	contractmanifest "github.com/AlonaBot/AlonaBot/contracts/manifest"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/build/generate"
	"github.com/AlonaBot/AlonaBot/internal/core/build/pluginkit"
	components "github.com/AlonaBot/AlonaBot/internal/core/component"
	"github.com/AlonaBot/AlonaBot/internal/core/profile"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/core/state/policy"
	"github.com/AlonaBot/AlonaBot/internal/shared/componentresources"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

// prepareTestPackages 构建测试进程与初始安装包；失败时保留生成或编译错误。
func prepareTestPackages() error {
	if _, err := writeTestPackage(filepath.Join(binDir, "demo-package"), "demo", "plugin", "", "github.com/example/lifecycle", "1.0.0", filepath.Join(binDir, "lifecycle"), "", nil); err != nil {
		return err
	}

	for name, source := range map[string]string{"adapter-fixture": adapterFixtureSource, "job-fixture": jobFixtureSource} {
		file := filepath.Join(binDir, name+".go")
		if err := os.WriteFile(file, []byte(source), 0o600); err != nil {
			return err
		}

		var resources componentresources.Resources
		if name == "adapter-fixture" {
			// 回环进程要内嵌和安装包相同的 Schema，才能读到 Core 为它准备的 output。
			schema, err := os.ReadFile(loopbackSchemaFile)
			if err != nil {
				return err
			}
			resources.AdapterConfigSchema = schema
		}
		if err := buildResourceFixture(filepath.Join(binDir, name), file, resources, nil); err != nil {
			return err
		}
	}

	return buildCommandFixture()
}

// buildCommandFixture 通过 pluginkit 生成工具 Schema 并构建管理测试共用的提供方。
func buildCommandFixture() error {
	// 用独立模块覆盖工程构建时的跨包工具注册，而不是直接在测试包注册工具。
	root, err := filepath.Abs("../..")
	if err != nil {
		return err
	}
	dir := filepath.Join(binDir, "commands-source")
	if err := os.MkdirAll(filepath.Join(dir, "registertool"), 0o700); err != nil {
		return err
	}
	for name, source := range map[string]string{
		"go.mod":      "module example.com/commands\ngo 1.27.5\nrequire github.com/AlonaBot/AlonaBot v0.0.0\nreplace github.com/AlonaBot/AlonaBot => " + strconv.Quote(root) + "\n",
		"plugin.yaml": "id: commands\nname: Commands\nversion: 1.0.0\nsource: github.com/example/commands\nrole: plugin\n",
		"plugin.go":   commandFixtureSource, "registertool/register.go": commandToolWrapperSource,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(source), 0o600); err != nil {
			return err
		}
	}

	command := exec.Command("go", "mod", "tidy")
	command.Dir = dir
	if output, err := command.CombinedOutput(); err != nil {
		return fmt.Errorf("resolve command fixture dependencies: %w: %s", err, output)
	}
	build, err := pluginkit.BuildDev(context.Background(), dir, filepath.Join(binDir, "commands-build"))
	if err != nil {
		return err
	}
	return os.Rename(build.Executable, filepath.Join(binDir, "command-fixture"))
}

// fixtureBuildCommand 从 Core module 构建协议协作进程，并沿用外层测试的 race 依赖缓存。
func fixtureBuildCommand(args ...string) *exec.Cmd {
	build := []string{"build"}
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, setting := range info.Settings {
			if setting.Key == "-race" && setting.Value == "true" {
				build = append(build, "-race")
			}
		}
	}
	command := exec.Command("go", append(build, args...)...)
	command.Dir = "../.."
	return command
}

// fixtureResourceOverlay 将显式资源与已有故障替换合并到同一 Go overlay。
func fixtureResourceOverlay(path string, resources componentresources.Resources, replacements map[string]string) (string, error) {
	source, err := generate.ResourceSource([]componentresources.Binding{{Entry: "main", Resources: resources}}, "main", nil)
	if err != nil {
		return "", err
	}
	original, err := filepath.Abs("../../internal/shared/componentresources/lookup.go")
	if err != nil {
		return "", err
	}
	generated := strings.TrimSuffix(path, ".json") + "-resources.go"
	if err := os.WriteFile(generated, source, 0o600); err != nil {
		return "", err
	}

	paths := make(map[string]string, len(replacements)+1)
	for from, to := range replacements {
		paths[from] = to
	}
	paths[original] = generated
	raw, err := json.Marshal(map[string]map[string]string{"Replace": paths})
	if err != nil {
		return "", err
	}
	return path, os.WriteFile(path, raw, 0o600)
}

// buildResourceFixture 按外层测试的构建选项链接带资源的独立协议协作进程。
func buildResourceFixture(executable, source string, resources componentresources.Resources, replacements map[string]string) error {
	overlay, err := fixtureResourceOverlay(executable+"-overlay.json", resources, replacements)
	if err != nil {
		return err
	}
	output, err := fixtureBuildCommand("-overlay", overlay, "-o", executable, source).CombinedOutput()
	if err != nil {
		return fmt.Errorf("build fixture %s: %w\n%s", executable, err, output)
	}
	return nil
}

// TestManagementLifecycle 验证管理 CLI、HTTP、组件依赖、替换及设置写回的生命周期。
func TestManagementLifecycle(t *testing.T) {
	dir := t.TempDir()
	c := startEmptyCore(t, dir, "--listen", "127.0.0.1:0", "--log-format", "json")
	c.management(t, dir, "", "plugin", "install", filepath.Join(binDir, "demo-package", "package.tar.gz"), "--yes")
	item := findPackage(t, c, dir, "demo")
	if item.Enabled || item.Active != "" || item.State != "Installed" || item.Signed {
		t.Fatalf("installed: %+v", item)
	}
	c.management(t, dir, "", "plugin", "enable", "demo")
	first := findPackage(t, c, dir, "demo")
	session := lastSession(t, c)
	if !first.Enabled || first.Active == "" || first.State != "Activated" {
		t.Fatalf("enabled: %+v", first)
	}
	c.management(t, dir, "", "plugin", "restart", "demo")
	second := findPackage(t, c, dir, "demo")
	if second.Active != first.Active || lastSession(t, c) == session {
		t.Fatalf("restart changed generation or reused session: %+v", second)
	}
	stopTestCore(t, c)
	t.Run("plugin-data", testManagementPluginData)
	t.Run("sleep-capable-runtime", func(t *testing.T) {
		// id 和 source 标识本用例安装的休眠测试插件。
		const id, source = "demo", "github.com/example/lifecycle"
		archive := testPackage(t, id, "plugin", "", source, "sleep_capable: true\n", nil)
		dir := t.TempDir()
		start := func() *core { return startEmptyCore(t, dir, "--listen", "127.0.0.1:0", "--log-format", "json") }
		c := start()
		c.management(t, dir, "", "plugin", "install", archive, "--yes")
		c.management(t, dir, "", "plugin", "enable", id)
		active := findPackage(t, c, dir, id)
		if !active.Enabled || active.Active == "" || active.State != "Activated" || active.RuntimeState != string(component.RuntimeActive) {
			t.Fatalf("enabled package: %+v", active)
		}
		c.management(t, dir, "", "plugin", "disable", id)
		checkStopped := func(c *core) {
			t.Helper()
			item := findPackage(t, c, dir, id)
			if item.Enabled || item.Uninstalled || item.Active != active.Active || item.Version != active.Version || item.Source != source || item.State != "Stopped" || item.RuntimeState != string(component.RuntimeStopped) {
				t.Fatalf("disabled package: %+v", item)
			}
		}
		checkStopped(c)
		stopTestCore(t, c)
		c = start()
		checkStopped(c)
		stopTestCore(t, c)
	})
	t.Run("static-job-and-token-rotation", func(t *testing.T) {
		dir := t.TempDir()
		c := startEmptyCore(t, dir, "--listen", "127.0.0.1:0")
		address := c.address()
		raw, err := os.ReadFile(filepath.Join(dir, "admin_token"))
		if err != nil {
			t.Fatal(err)
		}
		token := strings.TrimSpace(string(raw))
		base, err := url.Parse(settings.Defaults().BaseURL)
		if err != nil {
			t.Fatal(err)
		}
		call := func(method, path, token, csrf string, cookie *http.Cookie) (int, []byte, []*http.Cookie) {
			t.Helper()
			body, err := json.Marshal(map[string]string{"token": token})
			if err != nil {
				t.Fatal(err)
			}
			request, err := http.NewRequestWithContext(t.Context(), method, "http://"+address+path, bytes.NewReader(body))
			if err != nil {
				t.Fatal(err)
			}
			request.Host = base.Host
			request.Header.Set("Origin", base.String())
			request.Header.Set("Content-Type", "application/json")
			request.Header.Set("X-Alonabot-CSRF", csrf)
			if cookie != nil {
				request.AddCookie(cookie)
			}
			response, err := http.DefaultClient.Do(request)
			if err != nil {
				t.Fatal(err)
			}
			raw, readErr := io.ReadAll(response.Body)
			if err := errors.Join(readErr, response.Body.Close()); err != nil {
				t.Fatal(err)
			}
			return response.StatusCode, raw, response.Cookies()
		}
		status, raw, cookies := call(http.MethodPost, "/api/auth/login", token, "", nil)
		var login struct {
			CSRFToken string `json:"csrf_token"`
		}
		if status != http.StatusOK || json.Unmarshal(raw, &login) != nil || login.CSRFToken == "" || len(cookies) != 1 {
			t.Fatalf("login status=%d", status)
		}
		cookie := cookies[0]
		archive, err := writeTestPackage(t.TempDir(), "jobs", "plugin", "", "github.com/example/jobs", "1.0.0", filepath.Join(binDir, "job-fixture"), "", nil)
		if err != nil {
			t.Fatal(err)
		}
		c.management(t, dir, token, "plugin", "install", archive, "--yes")
		c.management(t, dir, token, "plugin", "enable", "jobs")
		if status, raw, _ := call(http.MethodPost, "/api/v1/plugins/jobs/jobs/pulse/pause", "", login.CSRFToken, cookie); status != http.StatusOK {
			t.Fatalf("pause status=%d: %s", status, raw)
		}
		lastRun := func() int64 {
			t.Helper()
			status, raw, _ := call(http.MethodGet, "/plugins/jobs/runs", "", "", cookie)
			var stamp int64
			if status != http.StatusOK || json.Unmarshal(raw, &stamp) != nil {
				t.Fatalf("job runs status=%d: %s", status, raw)
			}
			return stamp
		}
		// 暂停前已派发的 Handler 可能仍在途，先以调度状态确认它完成交付。
		status, raw, _ = call(http.MethodGet, "/api/v1/plugins/jobs/jobs", "", "", cookie)
		var jobs struct {
			Jobs []struct {
				Paused    bool       `json:"paused"`
				LastRunAt *time.Time `json:"last_run_at"`
				NextRunAt *time.Time `json:"next_run_at"`
			}
		}
		if status != http.StatusOK || json.Unmarshal(raw, &jobs) != nil || len(jobs.Jobs) != 1 || !jobs.Jobs[0].Paused || jobs.Jobs[0].NextRunAt != nil {
			t.Fatalf("paused jobs status=%d: %s", status, raw)
		}
		if jobs.Jobs[0].LastRunAt != nil {
			deadline := time.Now().Add(5 * time.Second)
			for lastRun() < jobs.Jobs[0].LastRunAt.UnixMilli() {
				if time.Now().After(deadline) {
					t.Fatal("pending job did not reach the plugin")
				}
				time.Sleep(10 * time.Millisecond)
			}
		}
		pausedRun := lastRun()
		time.Sleep(2 * time.Second)
		if got := lastRun(); got != pausedRun {
			t.Fatalf("paused job fired: before=%d after=%d", pausedRun, got)
		}
		if status, raw, _ := call(http.MethodPost, "/api/v1/plugins/jobs/jobs/pulse/resume", "", login.CSRFToken, cookie); status != http.StatusOK {
			t.Fatalf("resume status=%d: %s", status, raw)
		}
		deadline := time.Now().Add(5 * time.Second)
		for lastRun() == pausedRun {
			if time.Now().After(deadline) {
				t.Fatal("resumed job did not fire")
			}
			time.Sleep(10 * time.Millisecond)
		}
		status, raw, _ = call(http.MethodPost, "/api/auth/token/rotate", token, login.CSRFToken, cookie)
		var rotated struct {
			Token string `json:"token"`
		}
		if status != http.StatusOK || json.Unmarshal(raw, &rotated) != nil || rotated.Token == "" || rotated.Token == token {
			t.Fatalf("token rotation status=%d", status)
		}
		if status, _, _ := call(http.MethodGet, "/api/auth/session", "", "", cookie); status != http.StatusUnauthorized {
			t.Fatalf("old session status=%d", status)
		}
		status, raw, cookies = call(http.MethodPost, "/api/auth/login", rotated.Token, "", nil)
		if status != http.StatusOK || json.Unmarshal(raw, &login) != nil || login.CSRFToken == "" || len(cookies) != 1 {
			t.Fatalf("new token login status=%d", status)
		}
		stopTestCore(t, c)
	})
	t.Run("tool-policies", func(t *testing.T) {
		dir := t.TempDir()
		c := startEmptyCore(t, dir, "--listen", "127.0.0.1:0")
		archive, err := writeTestPackage(t.TempDir(), "commands", "plugin", "", "github.com/example/commands", "1.0.0", filepath.Join(binDir, "command-fixture"), "", nil)
		if err != nil {
			t.Fatal(err)
		}
		c.management(t, dir, "", "plugin", "install", archive, "--yes")
		c.management(t, dir, "", "plugin", "enable", "commands")
		check := func(overridden bool) {
			t.Helper()
			status, body := fixtureHTTP(t, c, dir, http.MethodGet, "/api/v1/tools/policies")
			var directory struct {
				Policies []struct{ Service, Effect, Default, Override string }
			}
			if status != http.StatusOK || json.Unmarshal(body, &directory) != nil {
				t.Fatalf("policies: %d %s", status, body)
			}
			want := map[string]string{"read": "read_only", "write": "write", "remove": "destructive", "unknown": "unspecified"}
			if len(directory.Policies) != len(want) {
				t.Fatalf("policies = %s", body)
			}
			for _, entry := range directory.Policies {
				override := "inherit"
				if overridden && entry.Service == "read" {
					override = "deny"
				}
				if overridden && entry.Service == "write" {
					override = "allow"
				}
				if entry.Effect != want[entry.Service] || entry.Default != "confirm" || entry.Override != override {
					t.Errorf("policy = %+v, want effect=%s confirm/%s", entry, want[entry.Service], override)
				}
			}
		}
		check(false)
		token, err := os.ReadFile(filepath.Join(dir, "admin_token"))
		if err != nil {
			t.Fatal(err)
		}
		request, err := http.NewRequest(http.MethodPut, "http://"+c.address()+"/api/v1/tools/policies", strings.NewReader(`{"items":[{"plugin_id":"commands","service":"read","policy":"deny"},{"plugin_id":"commands","service":"write","policy":"allow"}]}`))
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(token)))
		request.Header.Set("Content-Type", "application/json")
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		body, readError := io.ReadAll(response.Body)
		closeError := response.Body.Close()
		if response.StatusCode != http.StatusOK || readError != nil || closeError != nil || strings.TrimSpace(string(body)) != "{}" {
			t.Fatalf("batch PUT: status=%d body=%s read=%v close=%v", response.StatusCode, body, readError, closeError)
		}
		check(true)
		stopTestCore(t, c)
	})
	t.Run("changelog", func(t *testing.T) {
		archive, err := pluginkit.Pack(t.Context(), generate.Options{Dir: "../../examples/plugins/showcase"}, t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		dir := t.TempDir()
		c := startEmptyCore(t, dir, "--listen", "127.0.0.1:0", "--log-format", "json")
		c.management(t, dir, "", "plugin", "install", archive, "--yes")
		status, raw := fixtureHTTP(t, c, dir, http.MethodGet, "/api/v1/packages/showcase/changelog")
		var got struct {
			Locale  string `json:"locale"`
			Entries []struct {
				Version  string `json:"version"`
				Date     string `json:"date"`
				Markdown string `json:"markdown"`
			} `json:"entries"`
		}
		if status != http.StatusOK || json.Unmarshal(raw, &got) != nil {
			t.Fatalf("changelog: %d %s", status, raw)
		}
		source, err := os.ReadFile("../../examples/plugins/showcase/CHANGELOG.md")
		if err != nil {
			t.Fatal(err)
		}
		_, body, ok := strings.Cut(string(source), "## [0.1.0] - 2026-11-17\n")
		if !ok || got.Locale != "en-US" || len(got.Entries) != 1 || got.Entries[0].Version != "0.1.0" || got.Entries[0].Date != "2026-11-17" || got.Entries[0].Markdown != body || bytes.Contains(raw, []byte("[Unreleased]")) {
			t.Fatalf("changelog entries: %s", raw)
		}
		stopTestCore(t, c)
	})
	t.Run("configuration-corrections-and-prune", func(t *testing.T) {
		archive := weatherProfilePackage(t, `{"count":{"type":"int","default":7}}`, "1.0.0")
		dir := t.TempDir()
		c := startEmptyCore(t, dir, "--listen", "127.0.0.1:0")
		c.management(t, dir, "", "plugin", "install", archive, "--yes")
		name := filepath.Join(dir, "plugins", "weather", "config.json")
		if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(`{"count":{},"obsolete":"kept"}`), 0o600); err != nil {
			t.Fatal(err)
		}
		c.management(t, dir, "", "plugin", "enable", "weather")
		initial := findPackage(t, c, dir, "weather")
		if initial.State != "Activated" {
			t.Fatalf("corrected plugin did not start: %+v", initial)
		}
		token, err := os.ReadFile(filepath.Join(dir, "admin_token"))
		if err != nil {
			t.Fatal(err)
		}
		call := func(method, path string) []byte {
			t.Helper()
			request, err := http.NewRequestWithContext(t.Context(), method, "http://"+c.address()+path, nil)
			if err != nil {
				t.Fatal(err)
			}
			request.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(token)))
			response, err := http.DefaultClient.Do(request)
			if err != nil {
				t.Fatal(err)
			}
			raw, readErr := io.ReadAll(response.Body)
			if err := errors.Join(readErr, response.Body.Close()); err != nil {
				t.Fatal(err)
			}
			if response.StatusCode != http.StatusOK {
				t.Fatalf("%s %s: %d %s", method, path, response.StatusCode, raw)
			}
			return raw
		}
		var snapshot struct {
			Active      map[string]json.RawMessage `json:"active"`
			Corrections []struct {
				Path, Reason string
				Original     json.RawMessage
			} `json:"corrections"`
			Unknown []string `json:"unknown"`
		}
		raw := call(http.MethodGet, "/api/v1/plugins/weather/config")
		if err := json.Unmarshal(raw, &snapshot); err != nil || string(snapshot.Active["count"]) != "7" ||
			len(snapshot.Corrections) != 1 || snapshot.Corrections[0].Path != "$.count" || snapshot.Corrections[0].Reason != "reset" ||
			string(snapshot.Corrections[0].Original) != "{}" || !slices.Equal(snapshot.Unknown, []string{`$["obsolete"]`}) {
			t.Fatalf("configuration records = %s, error = %v", raw, err)
		}
		var pending struct {
			BaseGeneration string                     `json:"base_generation"`
			Config         map[string]json.RawMessage `json:"config"`
		}
		raw = call(http.MethodPost, "/api/v1/plugins/weather/config/prune")
		if err := json.Unmarshal(raw, &pending); err != nil || pending.BaseGeneration != initial.Active ||
			string(pending.Config["count"]) != "7" || pending.Config["obsolete"] != nil {
			t.Fatalf("pruned pending = %s, error = %v", raw, err)
		}
		call(http.MethodPost, "/api/v1/plugins/weather/reload")
		raw = call(http.MethodGet, "/api/v1/plugins/weather/config")
		snapshot.Active = nil
		if err := json.Unmarshal(raw, &snapshot); err != nil || snapshot.Active["obsolete"] != nil || len(snapshot.Unknown) != 0 || len(snapshot.Corrections) != 0 {
			t.Fatalf("reloaded pruned configuration = %s, error = %v", raw, err)
		}
		stopTestCore(t, c)
	})
	t.Run("configuration-examples", func(t *testing.T) {
		archive, err := pluginkit.Pack(t.Context(), generate.Options{Dir: "../../examples/plugins/showcase"}, t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		dir := t.TempDir()
		c := startEmptyCore(t, dir, "--listen", "127.0.0.1:0")
		c.management(t, dir, "", "plugin", "install", archive, "--yes")
		c.management(t, dir, "", "plugin", "enable", "showcase")
		token, err := os.ReadFile(filepath.Join(dir, "admin_token"))
		if err != nil {
			t.Fatal(err)
		}
		get := func(path, locale string) (http.Header, int, []byte) {
			t.Helper()
			request, err := http.NewRequest(http.MethodGet, "http://"+c.address()+path, nil)
			if err != nil {
				t.Fatal(err)
			}
			request.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(token)))
			request.Header.Set("Accept-Language", locale)
			response, err := http.DefaultClient.Do(request)
			if err != nil {
				t.Fatal(err)
			}
			body, readErr := io.ReadAll(response.Body)
			if err := errors.Join(readErr, response.Body.Close()); err != nil {
				t.Fatal(err)
			}
			return response.Header, response.StatusCode, body
		}
		_, resourceStatus, resourceBody := get("/api/v1/plugins/resources", "zh-CN")
		var resources struct {
			Plugins map[string]struct {
				Messages     map[string]map[string]string `json:"messages"`
				ConfigSchema map[string]json.RawMessage   `json:"config_schema"`
			} `json:"plugins"`
		}
		if err := json.Unmarshal(resourceBody, &resources); err != nil || resourceStatus != http.StatusOK || resources.Plugins["showcase"].ConfigSchema["greeting"] == nil {
			t.Fatalf("plugin resources: status = %d, body = %s, error = %v", resourceStatus, resourceBody, err)
		}
		for locale, want := range map[string]string{"en-US": "Hello, {name}!", "zh-CN": "你好，{name}！"} {
			if got := resources.Plugins["showcase"].Messages[locale]["hello_message"]; got != want {
				t.Fatalf("batch message for %s = %q, want %q", locale, got, want)
			}
			headers, status, body := get("/api/v1/plugins/showcase/i18n", locale)
			var translations struct {
				Locale   string            `json:"locale"`
				Messages map[string]string `json:"messages"`
			}
			if err := json.Unmarshal(body, &translations); err != nil || status != http.StatusOK || translations.Locale != locale || translations.Messages["hello_message"] != want {
				t.Fatalf("plugin messages: status = %d, body = %s, error = %v", status, body, err)
			}
			if headers.Get("Cache-Control") != "private, no-cache" || headers.Get("Vary") != "Accept-Language" || headers.Get("ETag") == "" {
				t.Fatalf("translation headers = %v", headers)
			}
		}
		icon, status, _ := get("/api/v1/packages/showcase/icon", "")
		if status != http.StatusOK {
			t.Fatalf("icon status = %d", status)
		}
		headers, status, body := get("/api/v1/packages/showcase/examples/greeting.png", "")
		image, err := os.ReadFile("../../examples/plugins/showcase/examples/greeting.png")
		if err != nil {
			t.Fatal(err)
		}
		if status != http.StatusOK || !bytes.Equal(body, image) || headers.Get("Content-Type") != "image/png" {
			t.Fatalf("example: status = %d, headers = %v, bytes = %d", status, headers, len(body))
		}
		for header, want := range map[string]string{"Content-Security-Policy": "sandbox; default-src 'none'; style-src 'unsafe-inline'", "X-Content-Type-Options": "nosniff"} {
			if headers.Get(header) != want || headers.Get(header) != icon.Get(header) {
				t.Fatalf("%s = %q, icon = %q, want %q", header, headers.Get(header), icon.Get(header), want)
			}
		}
		if _, status, _ := get("/api/v1/packages/showcase/examples/unreferenced.png", ""); status != http.StatusNotFound {
			t.Fatalf("unreferenced example status = %d", status)
		}
		stopTestCore(t, c)
	})
	t.Run("webui-process-command-invoked", func(t *testing.T) {
		// 1. 使用真实构建产物安装 WebUI、Adapter 与命令组件。
		archive := packWebUIFixture(t, "1.0.0", webUIFixtureSource, nil)
		dir := t.TempDir()
		// origin 用作 Core 的 base_url 和测试 HTTP 请求的 Origin。
		const origin = "http://webui.test:7650"
		if err := os.WriteFile(filepath.Join(dir, settings.FileName), []byte(`{"listen":"127.0.0.1:0","base_url":"`+origin+`"}`), 0o600); err != nil {
			t.Fatal(err)
		}
		c := startEmptyCore(t, dir)
		adapter := loopbackPackage(t)
		commands, err := writeTestPackage(t.TempDir(), "commands", "plugin", "", "github.com/example/commands", "1.0.0", filepath.Join(binDir, "command-fixture"), "", nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, path := range []string{archive, adapter, commands} {
			c.management(t, dir, "", "plugin", "install", path, "--yes")
		}
		c.management(t, dir, "", "adapter", "instance", "create", "alonabot-adapter-fixture", "one")
		for _, id := range []string{"alonabot-webui-fixture", "alonabot-adapter-fixture", "commands"} {
			c.management(t, dir, "", "plugin", "enable", id)
		}
		c.waitFor("fixture instance one started")
		var cookie *http.Cookie
		var csrf string
		send := func(method, path, body string, want int) (*http.Response, []byte) {
			t.Helper()
			request, err := http.NewRequest(method, "http://"+c.address()+path, strings.NewReader(body))
			if err != nil {
				t.Fatal(err)
			}
			request.Host = "webui.test"
			request.Header.Set("Origin", origin)
			request.Header.Set("Content-Type", "application/json")
			request.Header.Set("X-Alonabot-CSRF", csrf)
			if cookie != nil {
				request.AddCookie(cookie)
			}
			response, err := http.DefaultClient.Do(request)
			if err != nil {
				t.Fatal(err)
			}
			raw, readErr := io.ReadAll(response.Body)
			if err := errors.Join(readErr, response.Body.Close()); err != nil {
				t.Fatal(err)
			}
			if response.StatusCode != want {
				t.Fatalf("%s %s: %d, want %d: %s\n%s", method, path, response.StatusCode, want, raw, c.log())
			}
			return response, raw
		}

		// 2. 同一管理源的后台路由先拒绝匿名请求，再接受真实登录 Cookie。
		denied, _ := send(http.MethodGet, "/plugins/alonabot-webui-fixture/status", "", http.StatusUnauthorized)
		if got := denied.Header.Values("Cache-Control"); !slices.Equal(got, []string{"no-store"}) {
			t.Errorf("unauthenticated WebUI Cache-Control = %q, want no-store", got)
		}
		token, err := os.ReadFile(filepath.Join(dir, "admin_token"))
		if err != nil {
			t.Fatal(err)
		}
		input, err := json.Marshal(map[string]string{"token": strings.TrimSpace(string(token))})
		if err != nil {
			t.Fatal(err)
		}
		response, raw := send(http.MethodPost, "/api/auth/login", string(input), http.StatusOK)
		var login struct {
			CSRFToken string `json:"csrf_token"`
		}
		if err := json.Unmarshal(raw, &login); err != nil {
			t.Fatal(err)
		}
		if len(response.Cookies()) != 1 || login.CSRFToken == "" {
			t.Fatal("login did not return a cookie and CSRF token")
		}
		cookie, csrf = response.Cookies()[0], login.CSRFToken
		response, _ = send(http.MethodGet, "/plugins/alonabot-webui-fixture/status", "", http.StatusOK)
		if got := response.Header.Values("Cache-Control"); !slices.Equal(got, []string{"no-store"}) {
			t.Errorf("authenticated WebUI Cache-Control = %q, want no-store", got)
		}
		if strings.Contains(response.Header.Get("Content-Security-Policy"), "sandbox") {
			t.Fatal("WebUI backend was isolated from its management origin")
		}

		// 3. 经 Adapter 送入命令，再从 WebUI 进程读取其事件路由收到的结果。
		send(http.MethodPost, "/plugins/alonabot-adapter-fixture/deliver?instance=one&user=alice&text=%2Finspect", "", http.StatusNoContent)
		deadline := time.Now().Add(5 * time.Second)
		for {
			_, raw := send(http.MethodGet, "/plugins/alonabot-webui-fixture/status", "", http.StatusOK)
			var received []struct {
				PluginID, RouteID, CommandName, Result string
				DurationMS                             uint64
			}
			if err := json.Unmarshal(raw, &received); err != nil {
				t.Fatal(err)
			}
			if len(received) != 0 {
				if len(received) != 1 || received[0].PluginID != "commands" || received[0].RouteID != "cmd.inspect" || received[0].CommandName != "inspect" || received[0].Result != "ok" {
					t.Fatalf("command invocation results: %s", raw)
				}
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("WebUI received no command invocation: %s\n%s", raw, c.log())
			}
			time.Sleep(10 * time.Millisecond)
		}
		stopTestCore(t, c)
	})
	t.Run("profile-storage-and-assignments", func(t *testing.T) {
		dir := t.TempDir()
		c := startEmptyCore(t, dir, "--listen", "127.0.0.1:0")
		archive := weatherProfilePackage(t, `{"city":{"type":"string","profile":true},"plain":{"type":"string"}}`, "1.0.0")
		c.management(t, dir, "", "plugin", "install", archive, "--yes")
		c.management(t, dir, "", "plugin", "enable", "weather")
		adapter := loopbackPackage(t)
		c.management(t, dir, "", "plugin", "install", adapter, "--yes")
		c.management(t, dir, "", "adapter", "instance", "create", "alonabot-adapter-fixture", "one")
		var created struct {
			ID string `json:"id"`
		}
		output := c.management(t, dir, "", "profile", "create", "天气群")
		if err := json.Unmarshal([]byte(output), &created); err != nil || created.ID == "" {
			t.Fatalf("create: %s: %v", output, err)
		}
		c.management(t, dir, "", "profile", "set", created.ID, "weather", "city", `"北京"`)
		c.management(t, dir, "", "profile", "assign", created.ID, "one")
		c.management(t, dir, "", "profile", "assign", created.ID, "one:other:chat")
		status, raw := fixtureHTTP(t, c, dir, http.MethodGet, "/api/v1/profiles/assignments")
		var assignments profile.Assignments
		if status != http.StatusOK || json.Unmarshal(raw, &assignments) != nil || assignments.Instances["one"] != created.ID || len(assignments.Sessions) != 1 || assignments.Sessions[0] != (profile.Assignment{Session: "one:other:chat", Profile: created.ID}) {
			t.Fatalf("assignments: %d %s", status, raw)
		}
		status, raw = fixtureHTTP(t, c, dir, http.MethodGet, "/api/v1/profiles/"+created.ID+"/plugins")
		var plugins []profile.Plugin
		if status != http.StatusOK || json.Unmarshal(raw, &plugins) != nil || len(plugins) != 1 || plugins[0].PresetID == "" {
			t.Fatalf("plugin bindings: %d %s", status, raw)
		}
		status, raw = fixtureHTTP(t, c, dir, http.MethodGet, "/api/v1/plugins/weather/presets")
		var weatherPresets []profile.Preset
		if status != http.StatusOK || json.Unmarshal(raw, &weatherPresets) != nil || len(weatherPresets) != 1 || weatherPresets[0].ID != plugins[0].PresetID || string(weatherPresets[0].Overrides["city"]) != `"北京"` {
			t.Fatalf("preset overrides: %d %s", status, raw)
		}
		token, err := os.ReadFile(filepath.Join(dir, "admin_token"))
		if err != nil {
			t.Fatal(err)
		}
		request, err := http.NewRequest(http.MethodPatch, "http://"+c.address()+"/api/v1/profiles/"+created.ID+"/plugins/weather", strings.NewReader(`{"overrides":{"plain":"rejected"}}`))
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(token)))
		request.Header.Set("Content-Type", "application/json")
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		raw, err = io.ReadAll(response.Body)
		if closeErr := response.Body.Close(); err != nil || closeErr != nil {
			t.Fatalf("read invalid override: %v %v", err, closeErr)
		}
		if response.StatusCode != http.StatusBadRequest || !bytes.Contains(raw, []byte("plain")) {
			t.Fatalf("unmarked field: %d %s", response.StatusCode, raw)
		}
		c.management(t, dir, "", "profile", "delete", created.ID)
		assignments = profile.Assignments{}
		status, raw = fixtureHTTP(t, c, dir, http.MethodGet, "/api/v1/profiles/assignments")
		if status != http.StatusOK || json.Unmarshal(raw, &assignments) != nil || len(assignments.Instances) != 0 || len(assignments.Sessions) != 0 {
			t.Fatalf("deleted assignments: %d %s", status, raw)
		}
		var remaining []profile.Profile
		output = c.management(t, dir, "", "profile", "list")
		if json.Unmarshal([]byte(output), &remaining) != nil || len(remaining) != 1 || remaining[0].ID != "default" {
			t.Fatalf("fallback: %s", output)
		}
		stopTestCore(t, c)
	})
	t.Run("profile-dispatch", func(t *testing.T) {
		// 1. 启动天气插件和两个账号。只给第一个账号的会话分配 Profile。
		dir := t.TempDir()
		c := startEmptyCore(t, dir, "--listen", "127.0.0.1:0", "--log-format", "json")
		adapter := loopbackPackage(t)
		weather := weatherProfilePackage(t, `{"city":{"type":"string","profile":true,"default":"base"}}`, "1.0.0")
		observer := packWebUIFixture(t, "1.0.0", webUIFixtureSource, nil)
		for _, archive := range []string{adapter, observer, weather} {
			c.management(t, dir, "", "plugin", "install", archive, "--yes")
		}
		for _, instance := range []string{"one", "two"} {
			c.management(t, dir, "", "adapter", "instance", "create", "alonabot-adapter-fixture", instance)
		}
		// weather 最后启动，lastSession 记录它自己的真实 Session。
		for _, id := range []string{"alonabot-adapter-fixture", "alonabot-webui-fixture", "weather"} {
			c.management(t, dir, "", "plugin", "enable", id)
		}
		c.waitFor("fixture instance two started")
		session := lastSession(t, c)
		var created struct {
			ID string `json:"id"`
		}
		output := c.management(t, dir, "", "profile", "create", "会话一")
		if err := json.Unmarshal([]byte(output), &created); err != nil || created.ID == "" {
			t.Fatalf("create: %s: %v", output, err)
		}
		c.management(t, dir, "", "profile", "set", created.ID, "weather", "city", `"first"`)
		c.management(t, dir, "", "profile", "assign", created.ID, "one:other:chat")
		var wantReplies []string
		calls := 0
		invoke := func(instance, want, result string) {
			t.Helper()
			calls++
			if want != "" {
				wantReplies = append(wantReplies, want)
			}
			status, raw := fixtureHTTP(t, c, dir, http.MethodPost, "/plugins/alonabot-adapter-fixture/deliver?instance="+instance+"&user=alice&text=%2Fcity")
			if status != http.StatusNoContent {
				t.Fatalf("deliver: %d %s", status, raw)
			}
			deadline := time.Now().Add(5 * time.Second)
			for {
				status, raw = fixtureHTTP(t, c, dir, http.MethodGet, "/plugins/alonabot-webui-fixture/status")
				var outcomes []struct{ PluginID, Result string }
				if status != http.StatusOK || json.Unmarshal(raw, &outcomes) != nil {
					t.Fatalf("outcomes: %d %s", status, raw)
				}
				status, sent := fixtureHTTP(t, c, dir, http.MethodGet, "/plugins/alonabot-adapter-fixture/sent")
				var replies []string
				if status != http.StatusOK || json.Unmarshal(sent, &replies) != nil {
					t.Fatalf("replies: %d %s", status, sent)
				}
				if len(outcomes) == calls && slices.Equal(replies, wantReplies) {
					if outcomes[calls-1].PluginID != "weather" || outcomes[calls-1].Result != result {
						t.Fatalf("outcomes: %s", raw)
					}
					return
				}
				if time.Now().After(deadline) {
					t.Fatalf("profile dispatch: outcomes=%s replies=%s want=%v\n%s", raw, sent, wantReplies, c.log())
				}
				time.Sleep(10 * time.Millisecond)
			}
		}

		// 2. 先确认两会话读取各自的配置。更新 Profile 后，确认只有第一个会话的结果变了。
		invoke("one", "first", "ok")
		invoke("two", "base", "ok")
		c.management(t, dir, "", "profile", "set", created.ID, "weather", "city", `"updated"`)
		invoke("one", "updated", "ok")
		if lastSession(t, c) != session {
			t.Fatal("override update restarted the plugin Session")
		}

		// 3. 经管理 API 关闭会话一插件；观察真实 denied 结果，再确认另一会话继续工作。
		token, err := os.ReadFile(filepath.Join(dir, "admin_token"))
		if err != nil {
			t.Fatal(err)
		}
		request, err := http.NewRequest(http.MethodPatch, "http://"+c.address()+"/api/v1/profiles/"+created.ID+"/plugins/weather", strings.NewReader(`{"enabled":false}`))
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(token)))
		request.Header.Set("Content-Type", "application/json")
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		raw, readErr := io.ReadAll(response.Body)
		if err := errors.Join(readErr, response.Body.Close()); err != nil {
			t.Fatal(err)
		}
		if response.StatusCode != http.StatusOK {
			t.Fatalf("disable: %d %s", response.StatusCode, raw)
		}
		invoke("one", "", "denied")
		putPlatform(t, c, dir, created.ID, `{"reply":{"command_denied":true}}`)
		invoke("one", "/city is disabled.", "denied")
		invoke("two", "base", "ok")

		// 4. 旧客户端保存 default 后仍提示权限不足，显式关闭的会话保持静默。
		putPlatform(t, c, dir, "default", `{"command_prefixes":["/"],"reply":{"command_denied":true,"mention_sender":false,"quote":false,"prefix":"","forward_threshold":0}}`)
		putPlatform(t, c, dir, "default", `{"command_prefixes":["/"],"reply":{"mention_sender":false,"quote":false,"prefix":"","forward_threshold":0}}`)
		putPlatform(t, c, dir, created.ID, `{"reply":{"command_denied":false}}`)
		if status, body := fixtureHTTP(t, c, dir, http.MethodPut, "/api/v1/plugins/weather/policies", `{"scope":{"kind":"plugin"},"permissions":["admin"]}`); status != http.StatusOK {
			t.Fatalf("set command permissions: %d %s", status, body)
		}
		invoke("one", "", "denied")
		invoke("two", "You do not have permission to use /city.", "denied")
		stopTestCore(t, c)
	})
	t.Run("platform-replies", func(t *testing.T) {
		// 1. 启动回环账号和命令插件，给两个群会话配置不同的回复规则。
		dir := t.TempDir()
		c := startEmptyCore(t, dir, "--listen", "127.0.0.1:0")
		adapter := loopbackPackage(t)
		commands, err := writeTestPackage(t.TempDir(), "commands", "plugin", "", "github.com/example/commands", "1.0.0", filepath.Join(binDir, "command-fixture"), "", nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, archive := range []string{adapter, commands} {
			c.management(t, dir, "", "plugin", "install", archive, "--yes")
		}
		c.management(t, dir, "", "adapter", "instance", "create", "alonabot-adapter-fixture", "one")
		c.management(t, dir, "", "plugin", "enable", "alonabot-adapter-fixture")
		c.waitFor("fixture instance one started")
		c.management(t, dir, "", "plugin", "enable", "commands")
		var created struct{ ID string }
		output := c.management(t, dir, "", "profile", "create", "回复会话")
		if err := json.Unmarshal([]byte(output), &created); err != nil || created.ID == "" {
			t.Fatalf("create: %s: %v", output, err)
		}
		c.management(t, dir, "", "profile", "assign", created.ID, "one:group:other")
		putPlatform(t, c, dir, "default", `{"command_prefixes":["/"],"reply":{"mention_sender":true,"quote":true,"prefix":"D:","forward_threshold":0}}`)
		putPlatform(t, c, dir, created.ID, `{"command_prefixes":["?"],"reply":{"prefix":"P:"}}`)

		// 2. 显式套用回复配置的 Send 与自动回复共享标记；Edit 保留真实回执对应的修饰。
		var records []struct {
			Operation, Instance, Session, ID string
			Chain                            message.Chain
		}
		var hooks []message.Chain
		for n, chat := range []string{"chat", "other"} {
			status, raw := fixtureHTTP(t, c, dir, http.MethodPost, "/plugins/alonabot-adapter-fixture/deliver?instance=one&group=1&chat="+chat+"&user=alice&text="+url.QueryEscape([]string{"/reply", "?reply"}[n]))
			if status != http.StatusNoContent {
				t.Fatalf("deliver: %d %s", status, raw)
			}
			deadline := time.Now().Add(5 * time.Second)
			for {
				status, raw = fixtureHTTP(t, c, dir, http.MethodGet, "/plugins/alonabot-adapter-fixture/reply-records")
				if status != http.StatusOK || json.Unmarshal(raw, &records) != nil {
					t.Fatalf("records: %d %s", status, raw)
				}
				status, raw = fixtureHTTP(t, c, dir, http.MethodGet, "/plugins/commands/reply-hooks")
				if status != http.StatusOK || json.Unmarshal(raw, &hooks) != nil {
					t.Fatalf("hooks: %d %s", status, raw)
				}
				if len(records) == (n+1)*3 && len(hooks) == len(records) {
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("reply operations=%+v hooks=%+v\n%s", records, hooks, c.log())
				}
				time.Sleep(10 * time.Millisecond)
			}
			prefix := []string{"D:", "P:"}[n]
			first, edit, automatic := records[n*3], records[n*3+1], records[n*3+2]
			if first.Operation != "send" || first.Instance != "one" || first.Session != "one:group:"+chat || first.ID == "" || len(first.Chain) != 3 {
				t.Fatalf("first: %+v", first)
			}
			quote, quoteOK := first.Chain[0].(message.ReferenceSegment)
			mention, mentionOK := first.Chain[1].(message.MentionSegment)
			manual, manualOK := first.Chain[2].(message.TextSegment)
			if !quoteOK || !mentionOK || !manualOK || quote.Ref == "" || mention.ExternalUserID != "alice" || manual.Text != prefix+"manual" {
				t.Fatalf("first: %+v", first)
			}
			if edit.Operation != "edit" || edit.ID != first.ID || edit.Session != first.Session || len(edit.Chain) != 1 {
				t.Fatalf("edit: %+v", edit)
			}
			edited, editedOK := edit.Chain[0].(message.TextSegment)
			if !editedOK || edited.Text != "alice"+prefix+"edited" || len(edited.Entities) != 1 {
				t.Fatalf("edit: %+v", edit)
			}
			entity := edited.Entities[0]
			if entity.Type != message.EntityTextMention || entity.OffsetUTF16 != 0 || entity.LengthUTF16 != 5 || entity.ExternalUserID != "alice" {
				t.Fatalf("mention entity: %+v", entity)
			}
			if automatic.Operation != "send" || len(automatic.Chain) != 1 {
				t.Fatalf("automatic: %+v", automatic)
			}
			autoText, autoOK := automatic.Chain[0].(message.TextSegment)
			if !autoOK || autoText.Text != "automatic" {
				t.Fatalf("automatic: %+v", automatic)
			}
			// Reference 句柄在每次跨 Session 编码时重签；核对存在性与其余内容。
			for i := n * 3; i < (n+1)*3; i++ {
				if len(hooks[i]) != len(records[i].Chain) {
					t.Fatalf("hook chain: %+v != %+v", hooks[i], records[i].Chain)
				}
				for j, got := range hooks[i] {
					want := records[i].Chain[j]
					if reference, ok := got.(message.ReferenceSegment); ok {
						wantReference, ok := want.(message.ReferenceSegment)
						if !ok || (reference.Ref == "") != (wantReference.Ref == "") {
							t.Fatalf("hook reference: %+v != %+v", got, want)
						}
						wantReference.Ref = reference.Ref
						want = wantReference
					}
					if !reflect.DeepEqual(got, want) {
						t.Fatalf("hook segment: %+v != %+v", got, want)
					}
				}
			}
		}
		stopTestCore(t, c)
	})
	t.Run("profile-tool-policies", func(t *testing.T) {
		// 1. 启动工具提供方和调用方，给会话分配不同 Profile，作为权限对照。
		dir := t.TempDir()
		c := startEmptyCore(t, dir, "--listen", "127.0.0.1:0", "--log-format", "json")
		provider, err := writeTestPackage(t.TempDir(), "commands", "plugin", "", "github.com/example/commands", "1.0.0", filepath.Join(binDir, "command-fixture"), "", nil)
		if err != nil {
			t.Fatal(err)
		}
		caller := packWebUIFixture(t, "1.0.0", profileToolCallerSource, map[string]string{"plugin.yaml": "id: tool-caller\nname: Tool Caller\nversion: 1.0.0\nsource: example.com/webui\nrole: plugin\n"})
		adapter := loopbackPackage(t)
		for _, archive := range []string{provider, caller, adapter} {
			c.management(t, dir, "", "plugin", "install", archive, "--yes")
		}
		for _, instance := range []string{"one", "two"} {
			c.management(t, dir, "", "adapter", "instance", "create", "alonabot-adapter-fixture", instance)
		}
		for _, id := range []string{"commands", "tool-caller", "alonabot-adapter-fixture"} {
			c.management(t, dir, "", "plugin", "enable", id)
		}
		c.waitFor("fixture instance two started")
		update := func(method, path, body string) {
			t.Helper()
			if status, raw := fixtureHTTP(t, c, dir, method, path, body); status != http.StatusOK {
				t.Fatalf("update %s: %d %s", path, status, raw)
			}
		}
		update(http.MethodPut, "/api/v1/tools/policies", `{"plugin_id":"commands","service":"read","policy":"confirm"}`)
		profiles := make(map[string]string)
		for _, entry := range []struct{ instance, policy string }{{"one", "allow"}, {"two", "deny"}} {
			var created struct{ ID string }
			if raw := c.management(t, dir, "", "profile", "create", entry.instance); json.Unmarshal([]byte(raw), &created) != nil || created.ID == "" {
				t.Fatalf("create profile: %s", raw)
			}
			profiles[entry.instance] = created.ID
			c.management(t, dir, "", "profile", "assign", created.ID, entry.instance+":other:chat")
			update(http.MethodPut, "/api/v1/profiles/"+created.ID+"/tools", `{"items":[{"tool":"commands/read","policy":"`+entry.policy+`"}]}`)
		}
		type result struct {
			Code, Error string
			Tools       []struct {
				Name, Description, Policy string
				InputSchema               json.RawMessage
				Effect                    int
			}
			Result string
		}
		results := 0
		waitResult := func(code string) result {
			t.Helper()
			results++
			deadline := time.Now().Add(5 * time.Second)
			for {
				status, raw := fixtureHTTP(t, c, dir, http.MethodGet, "/plugins/tool-caller/results")
				var rows []result
				if status != http.StatusOK || json.Unmarshal(raw, &rows) != nil {
					t.Fatalf("results: %d %s", status, raw)
				}
				if len(rows) == results {
					if rows[results-1].Code != code {
						t.Fatalf("result: %+v, want %s", rows[results-1], code)
					}
					return rows[results-1]
				}
				if time.Now().After(deadline) {
					t.Fatalf("missing result %d: %s\n%s", results, raw, c.log())
				}
				time.Sleep(10 * time.Millisecond)
			}
		}
		deliver := func(instance, action string) {
			t.Helper()
			if status, raw := fixtureHTTP(t, c, dir, http.MethodPost, "/plugins/alonabot-adapter-fixture/deliver?instance="+instance+"&user=alice&text="+url.QueryEscape("/tools "+action)); status != http.StatusNoContent {
				t.Fatalf("deliver: %d %s", status, raw)
			}
		}
		checkCalls := func(want int) {
			t.Helper()
			status, raw := fixtureHTTP(t, c, dir, http.MethodGet, "/plugins/commands/calls")
			var got int
			if status != http.StatusOK || json.Unmarshal(raw, &got) != nil || got != want {
				t.Fatalf("calls: %d %s, want %d", status, raw, want)
			}
		}
		checkList := func(instance, policy string, count int) {
			t.Helper()
			deliver(instance, "list")
			out := waitResult("ERROR_CODE_UNSPECIFIED")
			if len(out.Tools) != count {
				t.Fatalf("%s list: %+v", instance, out.Tools)
			}
			found := false
			for _, item := range out.Tools {
				if item.Name == "commands/read" {
					found = true
					if item.Policy != policy || item.Description != "Fixture tool" || item.Effect != 1 {
						t.Fatalf("tool metadata: %+v", item)
					}
					var schema struct {
						Properties map[string]struct {
							Description string
							Enum        []string
						}
					}
					if err := json.Unmarshal(item.InputSchema, &schema); err != nil {
						t.Fatal(err)
					}
					if op := schema.Properties["op"]; op.Description != "Operation" || !slices.Equal(op.Enum, []string{"add", "patch", "remove"}) {
						t.Fatalf("tool input schema: %s", item.InputSchema)
					}
				}
			}
			if found != (policy != "") {
				t.Fatalf("%s read presence=%t, policy=%s", instance, found, policy)
			}
		}

		// 2. 两个会话共享全局 confirm，分别覆盖 allow 与 deny，核对真实执行次数。
		checkList("one", "allow", 4)
		checkList("two", "", 3)
		deliver("one", "invalid")
		waitResult("ERROR_CODE_INVALID_ARGUMENT")
		checkCalls(0)
		deliver("one", "invoke")
		if out := waitResult("ERROR_CODE_UNSPECIFIED"); out.Result != "{}" {
			t.Fatalf("invoke result: %s", out.Result)
		}
		checkCalls(1)
		deliver("two", "invoke")
		waitResult("ERROR_CODE_PERMISSION_DENIED")
		checkCalls(1)

		// 3. inherit 恢复全局 confirm，通过真实点击后只执行一次。
		update(http.MethodPut, "/api/v1/profiles/"+profiles["one"]+"/tools", `{"items":[{"tool":"commands/read","policy":"inherit"}]}`)
		checkList("one", "confirm", 4)
		deliver("one", "invoke")
		var tokens []string
		deadline := time.Now().Add(5 * time.Second)
		for len(tokens) == 0 {
			status, raw := fixtureHTTP(t, c, dir, http.MethodGet, "/plugins/alonabot-adapter-fixture/tokens")
			if status != http.StatusOK || json.Unmarshal(raw, &tokens) != nil {
				t.Fatalf("tokens: %d %s", status, raw)
			}
			if time.Now().After(deadline) {
				t.Fatalf("missing confirmation: %s\n%s", raw, c.log())
			}
			if len(tokens) == 0 {
				time.Sleep(10 * time.Millisecond)
			}
		}
		if len(tokens) != 2 {
			t.Fatalf("confirmation tokens: %v", tokens)
		}
		checkCalls(1)
		if status, raw := fixtureHTTP(t, c, dir, http.MethodPost, "/plugins/alonabot-adapter-fixture/click?instance=one&user=alice&token="+url.QueryEscape(tokens[0])); status != http.StatusNoContent {
			t.Fatalf("click: %d %s", status, raw)
		}
		waitResult("ERROR_CODE_UNSPECIFIED")
		checkCalls(2)

		// 4. 配置文件关闭插件后，即使覆盖 allow 也隐藏并拒绝工具。
		update(http.MethodPut, "/api/v1/profiles/"+profiles["one"]+"/tools", `{"items":[{"tool":"commands/read","policy":"allow"}]}`)
		update(http.MethodPatch, "/api/v1/profiles/"+profiles["one"]+"/plugins/commands", `{"enabled":false}`)
		checkList("one", "", 0)
		deliver("one", "invoke")
		waitResult("ERROR_CODE_PERMISSION_DENIED")
		checkCalls(2)
		stopTestCore(t, c)
	})

}

// webUIFixtureManifest 固定测试 WebUI 的资产路径与管理 API 主版本。
const webUIFixtureManifest = `id: alonabot-webui-fixture
name: WebUI Fixture
version: %s
role: webui
source: github.com/example/webui_fixture
assets: assets
admin_api_min_major: 3
admin_api_max_major: 3
`

// webUIFixtureSource 捕获命令调用事件，供测试通过状态路由读取。
const webUIFixtureSource = `package fixture

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"sync"

	"github.com/AlonaBot/AlonaBot/sdk"
	"github.com/AlonaBot/AlonaBot/sdk/event"
	"github.com/AlonaBot/AlonaBot/sdk/message"
	"github.com/AlonaBot/AlonaBot/sdk/permission/request"
)

func New() *sdk.Plugin {
	p := sdk.NewPlugin()
	var mu sync.Mutex
	var received []message.CommandInvokedPayload
	p.On(event.CommandInvoked).ID("command.invoked").Handle(func(_ *sdk.EventContext, payload *message.CommandInvokedPayload) error {
		mu.Lock()
		defer mu.Unlock()
		received = append(received, *payload)
		return nil
	})
	p.HTTP(http.MethodGet, "/status").Permission(request.WebUI).Handle(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "public, max-age=60")
		if err := json.NewEncoder(w).Encode(received); err != nil {
			slog.Error("write command invocation results failed", "error", err)
		}
	}))
	return p
}
`

// packWebUIFixture 打包含静态入口的 WebUI 验收组件。
func packWebUIFixture(t *testing.T, version, source string, files map[string]string) string {
	t.Helper()
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if files == nil {
		files = make(map[string]string)
	}
	if _, ok := files["plugin.yaml"]; !ok {
		files["plugin.yaml"] = fmt.Sprintf(webUIFixtureManifest, version)
	}
	files["assets/index.html"] = "static-original"
	if source != "" {
		files["main.go"] = source
		files["go.mod"] = "module example.com/webui\ngo 1.27.5\nrequire github.com/AlonaBot/AlonaBot v0.0.0\nreplace github.com/AlonaBot/AlonaBot => " + strconv.Quote(root) + "\n"
		// 只让临时 module 填充 SDK 的传递依赖。
		t.Setenv("GOFLAGS", os.Getenv("GOFLAGS")+" -mod=mod")
	}
	for name, raw := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	archive, err := pluginkit.Pack(t.Context(), generate.Options{Dir: dir}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return archive
}

// TestManagementDependencies 验证忽略旧适配器依赖后仍检查必需插件。
func TestManagementDependencies(t *testing.T) {
	dir := t.TempDir()
	c := startEmptyCore(t, dir, "--listen", "127.0.0.1:0")
	plugin := testPackage(t, "dependent", "plugin", "", "github.com/example/dependent", "adapter_dependencies:\n  - adapter_id: devloop\n    required: true\n", nil)
	c.management(t, dir, "", "plugin", "install", plugin, "--yes")
	c.management(t, dir, "", "plugin", "enable", "dependent")
	adapter := testPackage(t, "alonabot-adapter-fixture", "adapter", "devloop", "github.com/example/adapter", "", map[string][]byte{"adapter_config_schema.json": []byte(`{"token":{"type":"string","required":true}}`)})
	c.management(t, dir, "", "plugin", "install", adapter, "--yes")
	c.management(t, dir, "", "plugin", "enable", "alonabot-adapter-fixture")
	c.management(t, dir, "", "plugin", "disable", "alonabot-adapter-fixture")
	if findPackage(t, c, dir, "dependent").State != "Activated" || findPackage(t, c, dir, "alonabot-adapter-fixture").Enabled {
		t.Fatal("disabling the adapter changed the running plugin")
	}
	required := testPackage(t, "needs-plugin", "plugin", "", "github.com/example/needs-plugin", "plugin_dependencies: [{plugin_id: absent, required: true}]\n", nil)
	c.management(t, dir, "", "plugin", "install", required, "--yes")
	if output := managementFailure(t, c, dir, "plugin", "enable", "needs-plugin"); !strings.Contains(output, "FAILED_PRECONDITION") || !strings.Contains(output, "absent") {
		t.Fatal(output)
	}
	stopTestCore(t, c)
}

// TestManagementUninstallScopes 验证不同卸载范围对包、代次和数据的保留约定。
func TestManagementUninstallScopes(t *testing.T) {
	dir := t.TempDir()
	c := startCore(t, dir, "--listen", "127.0.0.1:0")
	c.waitActivation("demo")
	active := findPackage(t, c, dir, "demo").Active
	stopTestCore(t, c)
	store, err := state.Open(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Component.AddSecret(context.Background(), component.Secret{PluginID: "demo", RefID: "fixture-secret", Value: []byte("fixture-value")}); err != nil {
		t.Fatal(err)
	}
	// 保留配置引用该 secret，验证卸载范围时也适用正常引用回收规则。
	current, err := store.Component.CurrentConfig(context.Background(), "demo")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Component.PutPendingConfig(context.Background(), component.PendingConfig{PluginID: "demo", BaseGeneration: active, BaseRevision: current.Revision, ConfigJSON: `{"key":{"$secret_ref":"fixture-secret"}}`}); err != nil {
		t.Fatal(err)
	}
	if err := store.Policy.PutCommand(context.Background(), policy.Command{PluginID: "demo", Scope: "command:ping", Permissions: []string{"user"}}); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(dir, "plugins", "demo", "generations", active, "fixture.data")
	if err := os.MkdirAll(filepath.Dir(marker), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(marker, []byte("retained"), 0o600); err != nil {
		t.Fatal(err)
	}
	configuration := filepath.Join(dir, "plugins", "demo", "config.json")
	if err := os.WriteFile(configuration, []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	c = startEmptyCore(t, dir, "--listen", "127.0.0.1:0")
	c.waitActivation("demo")
	c.management(t, dir, "", "plugin", "uninstall", "demo")
	if !findPackage(t, c, dir, "demo").Uninstalled {
		t.Fatal("installation was not retained")
	}
	other := testPackage(t, "demo", "plugin", "", "github.com/other/lifecycle", "", nil)
	if output := managementFailure(t, c, dir, "plugin", "install", other, "--yes"); !strings.Contains(output, "PERMISSION_DENIED") {
		t.Fatal(output)
	}
	c.management(t, dir, "", "plugin", "install", filepath.Join(binDir, "demo-package", "package.tar.gz"), "--yes")
	if raw, err := os.ReadFile(marker); err != nil || string(raw) != "retained" {
		t.Fatalf("reinstall lost data: %s %v", raw, err)
	}
	c.management(t, dir, "", "plugin", "enable", "demo")
	if findPackage(t, c, dir, "demo").Active != active {
		t.Fatal("reinstall did not reuse active data")
	}
	if output := managementFailure(t, c, dir, "plugin", "uninstall", "demo", "--purge-data"); !strings.Contains(output, "generation") {
		t.Fatal(output)
	}
	c.management(t, dir, "", "plugin", "uninstall", "demo", "--purge-data", "--yes")
	if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("data remains: %v", err)
	}
	if _, err := os.Stat(configuration); err != nil {
		t.Fatalf("editing configuration was removed: %v", err)
	}
	stopTestCore(t, c)
	store, err = state.Open(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	secrets, err := store.Component.ListSecrets(context.Background(), "demo")
	if err != nil || len(secrets) != 1 {
		t.Fatalf("secret removed: %v %v", secrets, err)
	}
	policies, err := store.Policy.Commands(context.Background(), "demo")
	if err != nil || len(policies) != 1 {
		t.Fatalf("policy removed: %v %v", policies, err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	c = startEmptyCore(t, dir, "--listen", "127.0.0.1:0")
	if output := managementFailure(t, c, dir, "plugin", "uninstall", "demo", "--purge"); !strings.Contains(output, "secret") || !strings.Contains(output, "command_policy") {
		t.Fatal(output)
	}
	c.management(t, dir, "", "plugin", "uninstall", "demo", "--purge", "--yes")
	if output := c.management(t, dir, "", "plugin", "list"); strings.TrimSpace(output) != "[]" {
		t.Fatal(output)
	}
	if _, err := os.Stat(configuration); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("configuration remains: %v", err)
	}
	stopTestCore(t, c)
}

// TestManagementReplacement 验证替换安装来源时的管理准入规则。
func TestManagementReplacement(t *testing.T) {
	dir := t.TempDir()
	c := startEmptyCore(t, dir, "--listen", "127.0.0.1:0")
	first := testPackage(t, "alonabot-agent-first", "agent", "", "github.com/example/agent1", "", nil)
	second := testPackage(t, "alonabot-agent-second", "agent", "", "github.com/example/agent2", "", nil)
	c.management(t, dir, "", "plugin", "install", first, "--yes")
	c.management(t, dir, "", "plugin", "enable", "alonabot-agent-first")
	if output := managementFailure(t, c, dir, "plugin", "install", second, "--yes"); !strings.Contains(output, "ALREADY_EXISTS") || !strings.Contains(output, "alonabot-agent-first") {
		t.Fatal(output)
	}
	if output := managementFailure(t, c, dir, "plugin", "install", second, "--replace"); !strings.Contains(output, "alonabot-agent-first") {
		t.Fatal(output)
	}
	c.management(t, dir, "", "plugin", "install", second, "--replace", "--yes")
	if !findPackage(t, c, dir, "alonabot-agent-first").Uninstalled || !findPackage(t, c, dir, "alonabot-agent-second").Enabled {
		t.Fatal("replacement lost enabled state")
	}
	for _, id := range []string{"devloop", "another"} {
		archive := testPackage(t, "alonabot-adapter-"+id, "adapter", id, "github.com/example/"+id, "", map[string][]byte{"adapter_config_schema.json": []byte(`{}`)})
		c.management(t, dir, "", "plugin", "install", archive, "--yes")
		if findPackage(t, c, dir, "alonabot-adapter-"+id).Uninstalled {
			t.Fatal("different adapter IDs conflict")
		}
	}
	stopTestCore(t, c)
}

// TestManagementInstancesAndCommands 验证 Adapter 实例及作用域命令的管理操作。
func TestManagementInstancesAndCommands(t *testing.T) {
	t.Setenv("MANAGE_E2E_TOKEN", "fixture-credential-value")
	dir := t.TempDir()
	configuration := `{"listen":"127.0.0.1:0","command_prefixes":["!"],"admins":["devloop:initial"],"default_locale":"zh-CN"}`
	if err := os.WriteFile(filepath.Join(dir, settings.FileName), []byte(configuration), 0o600); err != nil {
		t.Fatal(err)
	}
	c := startEmptyCore(t, dir)

	// 此场景额外声明必填的秘密字段，验证管理命令时仍需保留回环账号的 output。
	adapter := testPackage(t, "alonabot-adapter-fixture", "adapter", "devloop", "github.com/example/adapter", "", map[string][]byte{"adapter_config_schema.json": []byte(`{"output":{"type":"string"},"token":{"type":"string","required":true,"secret":true}}`)})
	commands, err := writeTestPackage(t.TempDir(), "commands", "plugin", "", "github.com/example/commands", "1.0.0", filepath.Join(binDir, "command-fixture"), "", nil)
	if err != nil {
		t.Fatal(err)
	}
	c.management(t, dir, "", "plugin", "install", adapter, "--yes")
	c.management(t, dir, "", "plugin", "install", commands, "--yes")
	configFile := filepath.Join(t.TempDir(), "instance.json")
	if err := os.WriteFile(configFile, []byte(`{"token":"${MANAGE_E2E_TOKEN}"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"one", "two"} {
		c.management(t, dir, "", "adapter", "instance", "create", "alonabot-adapter-fixture", id, "--config", configFile)
	}
	raw, err := os.ReadFile(filepath.Join(dir, settings.FileName))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(raw, []byte("${MANAGE_E2E_TOKEN}")) || bytes.Contains(raw, []byte("fixture-credential-value")) {
		t.Fatal("credential reference was changed")
	}
	if adapter := findPackage(t, c, dir, "alonabot-adapter-fixture"); !adapter.Enabled || adapter.State != "Activated" {
		t.Fatalf("adapter was not automatically enabled: %+v", adapter)
	}
	c.management(t, dir, "", "plugin", "enable", "commands")
	for _, id := range []string{"one", "two"} {
		c.waitFor("fixture instance " + id + " started")
	}
	status, body := fixtureHTTP(t, c, dir, http.MethodGet, "/api/v1/instances")
	var instances struct {
		Instances []struct {
			ID string `json:"instance_id"`
		} `json:"instances"`
	}
	if status != http.StatusOK || json.Unmarshal(body, &instances) != nil {
		t.Fatalf("instances: %d %s", status, body)
	}
	if len(instances.Instances) != 2 || instances.Instances[0].ID != "one" || instances.Instances[1].ID != "two" {
		t.Fatalf("configured instances: %s", body)
	}
	check := func(instance, user, text, want string, count int) {
		t.Helper()
		path := "/plugins/alonabot-adapter-fixture/deliver?instance=" + instance + "&user=" + user + "&text=" + url.QueryEscape(text)
		if status, body := fixtureHTTP(t, c, dir, http.MethodPost, path); status != http.StatusNoContent {
			t.Fatalf("deliver: %d %s", status, body)
		}
		deadline := time.Now().Add(5 * time.Second)
		for {
			status, body := fixtureHTTP(t, c, dir, http.MethodGet, "/plugins/alonabot-adapter-fixture/sent")
			var sent []string
			if status != http.StatusOK || json.Unmarshal(body, &sent) != nil {
				t.Fatalf("sent: %d %s", status, body)
			}
			if len(sent) >= count {
				if len(sent) != count || !strings.HasPrefix(sent[count-1], want) {
					t.Fatalf("reply: %v, want %s", sent, want)
				}
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("missing reply %s: %s\n%s", want, body, c.log())
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	var selected struct{ ID string }
	output := c.management(t, dir, "", "profile", "create", "会话前缀")
	if err := json.Unmarshal([]byte(output), &selected); err != nil || selected.ID == "" {
		t.Fatalf("create profile: %s: %v", output, err)
	}
	putPlatform(t, c, dir, "default", `{"command_prefixes":["!"],"reply":{"mention_sender":false,"quote":false,"prefix":"","forward_threshold":0}}`)
	putPlatform(t, c, dir, selected.ID, `{"command_prefixes":["?"]}`)
	c.management(t, dir, "", "profile", "assign", selected.ID, "one:other:chat")
	check("one", "initial", "?inspect", "admin=true", 1)
	check("two", "new", "!inspect", "admin=false", 2)
	c.management(t, dir, "", "admin", "add", "devloop:new")
	check("two", "new", "!inspect", "admin=true", 3)
	c.management(t, dir, "", "adapter", "instance", "stop", "two")
	c.management(t, dir, "", "adapter", "instance", "start", "two")
	stopTestCore(t, c)
	c = startEmptyCore(t, dir)
	for _, id := range []string{"one", "two"} {
		c.waitFor("fixture instance " + id + " started")
	}
	listed := c.management(t, dir, "", "plugin", "list")
	if strings.Contains(listed, "fixture-credential-value") || strings.Contains(listed, "MANAGE_E2E_TOKEN") || strings.Contains(c.log(), "fixture-credential-value") {
		t.Fatal("credentials escaped through management or logs")
	}
	c.management(t, dir, "", "adapter", "instance", "delete", "two")
	raw, err = os.ReadFile(filepath.Join(dir, settings.FileName))
	if err != nil {
		t.Fatal(err)
	}
	var document struct {
		Adapters map[string]struct {
			Instances map[string]json.RawMessage `json:"instances"`
		} `json:"adapters"`
	}
	if err := json.Unmarshal(raw, &document); err != nil {
		t.Fatal(err)
	}
	if _, exists := document.Adapters["devloop"].Instances["two"]; exists {
		t.Fatal("deleted instance remains configured")
	}
	stopTestCore(t, c)
}

// putPlatform 写入测试平台实例配置，并等待 Core 接纳变更。
func putPlatform(t *testing.T, c *core, dir, id, body string) {
	t.Helper()
	token, err := os.ReadFile(filepath.Join(dir, "admin_token"))
	if err != nil {
		t.Fatal(err)
	}
	request, err := http.NewRequest(http.MethodPut, "http://"+c.address()+"/api/v1/profiles/"+id+"/platform", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(token)))
	request.Header.Set("Content-Type", "application/json")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	raw, readErr := io.ReadAll(response.Body)
	if err := errors.Join(readErr, response.Body.Close()); err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusOK {
		t.Fatalf("platform: %d %s", response.StatusCode, raw)
	}
}

// fixtureHTTP 启动为安装和更新测试提供组件资产的 HTTP 服务。
func fixtureHTTP(t *testing.T, c *core, dir, method, path string, body ...string) (int, []byte) {
	t.Helper()
	token, err := os.ReadFile(filepath.Join(dir, "admin_token"))
	if err != nil {
		t.Fatal(err)
	}
	var input io.Reader
	if len(body) > 0 {
		input = strings.NewReader(body[0])
	}
	request, err := http.NewRequest(method, "http://"+c.address()+path, input)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(token)))
	if len(body) > 0 {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := io.ReadAll(response.Body)
	if closeErr := response.Body.Close(); err != nil || closeErr != nil {
		t.Fatalf("read fixture HTTP: %v %v", err, closeErr)
	}
	return response.StatusCode, raw
}

// loopbackSchemaFile 指向回环示例的账号 Schema，供测试构建和打包复用。
const loopbackSchemaFile = "../../examples/devbot/adapter/adapter_config_schema.json"

// loopbackPackage 返回回环 Adapter 安装包的路径。
// 将示例的账号 Schema 放入包里，Core 才会为 output 填上默认值。
// 如果读取或打包失败，终止当前测试。
func loopbackPackage(t *testing.T) string {
	t.Helper()
	schema, err := os.ReadFile(loopbackSchemaFile)
	if err != nil {
		t.Fatal(err)
	}
	return testPackage(t, "alonabot-adapter-fixture", "adapter", "devloop", "github.com/example/adapter", "", map[string][]byte{"adapter_config_schema.json": schema})
}

// testPackage 构建管理场景使用的组件归档。
func testPackage(t *testing.T, id string, role contractmanifest.Role, adapter, source, extra string, resources map[string][]byte) string {
	t.Helper()
	binary := filepath.Join(binDir, "lifecycle")
	if role == contractmanifest.RoleAdapter {
		binary = filepath.Join(binDir, "adapter-fixture")
	}
	archive, err := writeTestPackage(t.TempDir(), id, role, adapter, source, "1.0.0", binary, extra, resources)
	if err != nil {
		t.Fatal(err)
	}
	return archive
}

// findPackage 从管理列表读取指定组件的状态。
func findPackage(t *testing.T, c *core, dir, id string) components.Package {
	t.Helper()
	var packages []components.Package
	if err := json.Unmarshal([]byte(c.management(t, dir, "", "plugin", "list")), &packages); err != nil {
		t.Fatal(err)
	}
	for _, item := range packages {
		if item.ID == id {
			return item
		}
	}
	t.Fatalf("package %s not listed", id)
	return components.Package{}
}

// stopTestCore 停止 Core 并等待进程回收。
func stopTestCore(t *testing.T, c *core) {
	t.Helper()
	if err := c.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if code := c.wait(15 * time.Second); code != 0 {
		t.Fatalf("Core exit %d: %s", code, c.log())
	}
}

// lastSession 读取组件最近一次启动的 Session 记录。
func lastSession(t *testing.T, c *core) string {
	t.Helper()
	c.waitFor(`"msg":"OnReady"`)
	var session string
	for _, line := range strings.Split(c.log(), "\n") {
		var item struct {
			Message string `json:"msg"`
			Session string `json:"session_id"`
		}
		if json.Unmarshal([]byte(line), &item) == nil && item.Message == "OnReady" {
			session = item.Session
		}
	}
	if session == "" {
		t.Fatal("plugin session was not logged")
	}
	return session
}

// managementFailure 执行预期失败的管理命令并核对失败输出。
func managementFailure(t *testing.T, c *core, dir string, args ...string) string {
	t.Helper()

	command := exec.Command(filepath.Join(binDir, "alonabot"), append(args, "--data-dir", dir, "--admin-url", "http://"+c.address())...)
	output, err := command.CombinedOutput()
	if err == nil {
		t.Fatalf("command unexpectedly succeeded: %v: %s", args, output)
	}
	return string(output)
}

// commandFixtureSource 登记测试命令、工具与观测入口。
const commandFixtureSource = `package fixture
import (
 "github.com/AlonaBot/AlonaBot/sdk/permission/request"

 "encoding/json"
 "fmt"
 "log/slog"
 "net/http"
 "sync"
 "sync/atomic"
 "example.com/commands/registertool"
 "github.com/AlonaBot/AlonaBot/sdk"
 "github.com/AlonaBot/AlonaBot/sdk/permission"
 "github.com/AlonaBot/AlonaBot/sdk/message"
 "github.com/AlonaBot/AlonaBot/sdk/send"
 "github.com/AlonaBot/AlonaBot/sdk/tool"
)
type toolArguments struct { Op string ` + "`json:\"op,omitempty\" jsonschema:\"Operation\" enum:\"add,patch,remove\"`" + ` }
type argumentsAlias = toolArguments
// register 将声明转发到另一个包的注册入口。
func register[In,Out any](owner *sdk.Plugin, name string, effect tool.Effect, fn func(*sdk.ToolContext, In)(Out,error)) { registertool.Register(owner,name,effect,fn) }
// New 登记命令、工具与测试观测入口。
func New() *sdk.Plugin {
 p:=sdk.NewPlugin()
 var mu sync.Mutex
 var hooks []message.Chain
 p.BeforeSend().ID("observe").Handle(func(_ *sdk.SendContext,_ string,m message.Chain)(message.Chain,error){mu.Lock();hooks=append(hooks,m);mu.Unlock();return nil,nil})
 p.HTTP(http.MethodGet, "/reply-hooks").Permission(request.WebUI).Handle(http.HandlerFunc(func(w http.ResponseWriter,_ *http.Request){mu.Lock();defer mu.Unlock();if err:=json.NewEncoder(w).Encode(hooks);err!=nil{slog.Error("write hooks","error",err)}}))
 p.Command("reply").Handle(func(c *sdk.CommandContext)(message.Content,error){
  result,err:=c.Send(message.Text("manual"),send.Options{ReplyConfig:true});if err!=nil{return nil,err}
  if _,err:=c.Edit(result.Ref(),message.Text("edited"));err!=nil{return nil,err}
  return message.Text("automatic"),nil
 })
 var calls atomic.Int64
 p.HTTP("GET", "/calls").Permission(request.WebUI).Handle(http.HandlerFunc(func(w http.ResponseWriter,_ *http.Request){if err:=json.NewEncoder(w).Encode(calls.Load());err!=nil{slog.Error("write calls failed","error",err)}}))
 p.Command("inspect").Handle(func(c *sdk.CommandContext)(message.Content,error){return message.Chain{message.Text(fmt.Sprintf("admin=%t",c.Has(permission.Admin)))},nil})
 p.Command("number").Handle(func(*sdk.CommandContext,struct{N int64})error{return nil})
 for _,entry:=range []struct{name string; effect tool.Effect}{{"read",tool.ReadOnly},{"write",tool.Write},{"remove",tool.Destructive},{"unknown",tool.Unspecified}}{
  register(p,entry.name,entry.effect,
   func(*sdk.ToolContext,argumentsAlias)(argumentsAlias,error){calls.Add(1);return argumentsAlias{},nil})
 }
 return p
}
`

// commandToolWrapperSource 提供跨包的泛型工具注册入口。
const commandToolWrapperSource = `package registertool
import (
 "github.com/AlonaBot/AlonaBot/sdk/permission/caller"
 "github.com/AlonaBot/AlonaBot/sdk"
 "github.com/AlonaBot/AlonaBot/sdk/tool"
)
// Register 将组件的工具声明交给 SDK。
func Register[In,Out any](owner *sdk.Plugin, name string, effect tool.Effect, fn func(*sdk.ToolContext, In)(Out,error)) { owner.Tool(name).Description("Fixture tool").Permission(caller.Any).DefaultPolicy(tool.DefaultConfirm).Effect(effect).Handle(fn) }
`

// profileToolCallerSource 记录会话列出和调用工具的结果，供 Profile 用例核对。
const profileToolCallerSource = `package fixture
import (
 "github.com/AlonaBot/AlonaBot/sdk/permission/request"

 "encoding/json"
 "log/slog"
 "net/http"
 "sync"
 "github.com/AlonaBot/AlonaBot/sdk"
 "github.com/AlonaBot/AlonaBot/sdk/errcode"
 "github.com/AlonaBot/AlonaBot/sdk/tool"
)
type toolResult struct { Code,Error,Result string; Tools []tool.Info }
func New()*sdk.Plugin{
 p:=sdk.NewPlugin();var mu sync.Mutex;results:=[]toolResult{}
 p.Command("tools").Handle(func(c *sdk.CommandContext,args struct{Action string})error{
  var out toolResult;var err error
  switch args.Action {
  case "list":out.Tools,err=tool.List(c)
  case "invoke","invalid":
   input:=json.RawMessage("{\"op\":\"add\"}")
   if args.Action=="invalid" {input=json.RawMessage("{\"op\":\"other\"}")}
   result,callErr:=tool.Invoke(c,"commands/read",input);out.Result,err=string(result.Content),callErr
  }
  out.Code=errcode.Of(err).String();if err!=nil{out.Error=err.Error()}
  mu.Lock();results=append(results,out);mu.Unlock();return nil
 })
 p.HTTP("GET", "/results").Permission(request.WebUI).Handle(http.HandlerFunc(func(w http.ResponseWriter,_ *http.Request){mu.Lock();defer mu.Unlock();if err:=json.NewEncoder(w).Encode(results);err!=nil{slog.Error("write tool results failed","error",err)}}))
 return p
}
`

// jobFixtureSource 提供测试调度的任务插件源码。
const jobFixtureSource = `package main
import (
 "github.com/AlonaBot/AlonaBot/sdk/permission/request"

 "encoding/json"
 "log/slog"
 "net/http"
 "os"
 "sync/atomic"
 "time"
 "github.com/AlonaBot/AlonaBot/sdk"
)
func main(){
 p:=sdk.NewPlugin()
 var lastRun atomic.Int64
 p.Every("pulse",time.Second).Handle(func(c *sdk.TaskContext)error{lastRun.Store(c.Event().OccurredAt.UnixMilli());return nil})
 p.HTTP(http.MethodGet, "/runs").Permission(request.WebUI).Handle(http.HandlerFunc(func(w http.ResponseWriter,_ *http.Request){if err:=json.NewEncoder(w).Encode(lastRun.Load());err!=nil{slog.Error("write runs","error",err)}}))
 if err:=sdk.Run(p);err!=nil{slog.Error("fixture failed","error",err);os.Exit(1)}
}
`

// adapterFixtureSource 包装回环 Adapter，提供入站投递与出站观察入口。
const adapterFixtureSource = `package main
import (
 "github.com/AlonaBot/AlonaBot/sdk/permission/request"

 "context"
 "encoding/json"
 "log/slog"
 "net/http"
 "os"
 "sync"
 "github.com/AlonaBot/AlonaBot/sdk/adapter"
 "github.com/AlonaBot/AlonaBot/sdk/message"
 "github.com/AlonaBot/AlonaBot/sdk/errcode"
 example "github.com/AlonaBot/AlonaBot/examples/devbot/adapter"
 "github.com/AlonaBot/AlonaBot/sdk/web"
)
type operation struct{Operation,Instance,Session,ID string;Chain message.Chain}
type platform struct {adapter.Adapter[*example.Instance]; mu sync.Mutex; cores map[string]adapter.Core; sent []string; records []operation; tokens []string}
type instance struct {*example.Instance; platform *platform; id string}
func (p *platform) Start(ctx *adapter.Context)(*instance,error){
 base,err:=p.Adapter.Start(ctx);if err!=nil{return nil,err}
 p.mu.Lock();p.cores[ctx.InstanceID]=ctx.Core;p.mu.Unlock()
 slog.Info("fixture instance "+ctx.InstanceID+" started")
 return &instance{Instance:base,platform:p,id:ctx.InstanceID},nil
}

// SendChain 委托一次文本操作发送整链，并将物理回执关联到全部顶层片段。
func(i *instance) SendChain(ctx context.Context,to string,chain message.Chain)(*message.SendResult,*errcode.Error){
 result,err:=i.Instance.SendText(ctx,to,message.TextSegment{Text:chain.Text()})
 // 回环整链只执行一次物理发送，回执覆盖该次发送的全部原片段。
 if result!=nil{indexes:=make([]uint32,len(chain));for n:=range chain{indexes[n]=uint32(n)};for n:=range result.PartResults{result.PartResults[n].SegmentIndexes=indexes}}
 i.platform.mu.Lock();defer i.platform.mu.Unlock();i.platform.sent=append(i.platform.sent,chain.Text())
 for _,segment:=range chain{if buttons,ok:=segment.(message.ButtonsSegment);ok{for _,row:=range buttons.Rows{for _,button:=range row{i.platform.tokens=append(i.platform.tokens,button.CoreToken)}}}}
 if result!=nil{i.platform.records=append(i.platform.records,operation{"send",i.id,to,result.PrimaryPlatformMessageID,chain})}
 return result,err
}
func(i *instance) Edit(_ context.Context,to,id string,chain message.Chain)(*message.SendResult,*errcode.Error){
 i.platform.mu.Lock();i.platform.records=append(i.platform.records,operation{"edit",i.id,to,id,chain});i.platform.mu.Unlock()
 indexes:=make([]uint32,len(chain));for n:=range chain{indexes[n]=uint32(n)}
 return &message.SendResult{Status:message.SendAccepted,Session:to,PrimaryPlatformMessageID:id,PlatformMessageIDs:[]string{id},PartResults:[]message.PartResult{{PartIndex:0,SegmentIndexes:indexes,Status:message.PartAccepted,PlatformMessageIDs:[]string{id}}}},nil
}

func(i *instance) Stop(ctx context.Context)error{
 i.platform.mu.Lock();delete(i.platform.cores,i.id);i.platform.mu.Unlock()
 slog.Info("fixture instance "+i.id+" stopped");return i.Instance.Stop(ctx)
}
func(p *platform) Registry()*adapter.Registry[*instance]{
 return adapter.NewRegistry[*instance]("devloop").Support(message.StandardButtons.Key(),adapter.FormatPolicy{}).Support(message.StandardQuote.Key(),adapter.FormatPolicy{})
}

// RegisterHTTP 登记测试用的事件交付与消息观察路由。
func(p *platform) RegisterHTTP(routes web.Registrar){
 routes.HTTP("POST", "/deliver").Permission(request.WebUI).Handle(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
  id:=r.URL.Query().Get("instance");p.mu.Lock();core:=p.cores[id];p.mu.Unlock()
  if core==nil{http.Error(w,"instance missing",404);return}
  chat:=r.URL.Query().Get("chat");if chat==""{chat="chat"};kind:=message.ChatUnspecified;if r.URL.Query().Get("group")=="1"{kind=message.ChatGroup}
  _,err:=core.Emit(r.Context(),&message.Event{Type:"message.created",AdapterID:"devloop",AdapterInstanceID:id,AccountID:id,Session:message.SID(id,kind,chat,""),ChatType:kind,Actor:&message.Actor{ExternalUserID:r.URL.Query().Get("user"),AdapterInstanceID:id},Payload:&message.CreatedPayload{PlatformMessageID:"fixture",Chain:message.Chain{message.Text(r.URL.Query().Get("text"))}}})
  if err!=nil{http.Error(w,err.Error(),500);return};w.WriteHeader(204)
 }))
 routes.HTTP("GET", "/sent").Permission(request.WebUI).Handle(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){p.mu.Lock();defer p.mu.Unlock();if err:=json.NewEncoder(w).Encode(p.sent);err!=nil{slog.Error("write sent failed","error",err)}}))
 routes.HTTP("GET", "/reply-records").Permission(request.WebUI).Handle(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){p.mu.Lock();defer p.mu.Unlock();if err:=json.NewEncoder(w).Encode(p.records);err!=nil{slog.Error("write records failed","error",err)}}))
 routes.HTTP("GET", "/tokens").Permission(request.WebUI).Handle(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){p.mu.Lock();defer p.mu.Unlock();if err:=json.NewEncoder(w).Encode(p.tokens);err!=nil{slog.Error("write tokens failed","error",err)}}))
 routes.HTTP("POST", "/click").Permission(request.WebUI).Handle(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
  id:=r.URL.Query().Get("instance");p.mu.Lock();core:=p.cores[id];p.mu.Unlock();if core==nil{http.Error(w,"instance missing",404);return}
  _,err:=core.Emit(r.Context(),&message.Event{Type:"button.clicked",AdapterID:"devloop",AdapterInstanceID:id,AccountID:id,Session:message.SID(id,message.ChatUnspecified,"chat",""),Actor:&message.Actor{ExternalUserID:r.URL.Query().Get("user"),AdapterInstanceID:id},Payload:&message.ButtonClickedPayload{Value:r.URL.Query().Get("token")}})
  if err!=nil{http.Error(w,err.Error(),500);return};w.WriteHeader(204)
 }))
}
func main(){p:=&platform{Adapter:example.New(),cores:map[string]adapter.Core{}};if err:=adapter.Run(p);err!=nil{slog.Error("fixture failed","error",err);os.Exit(1)}}
`

// writeTestPackage 把真实二进制与内层 manifest 打成独立安装归档。
func writeTestPackage(dir, id string, role contractmanifest.Role, adapterID, source, version, executable, extra string, resources map[string][]byte) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	platformOS, arch := runtime.GOOS, runtime.GOARCH
	manifest := fmt.Sprintf("manifest_version: 1\nid: %s\nname: Integration Fixture\nversion: %s\nsource: %s\nrole: %s\n", id, version, source, role)
	if role == contractmanifest.RoleWebUI {
		platformOS, arch = "any", "any"
		manifest += "assets: public\nadmin_api_min_major: 3\nadmin_api_max_major: 3\n"
	} else {
		manifest += fmt.Sprintf("protocol_min_major: %d\nprotocol_max_major: %d\nrequired_capabilities: []\nentrypoint: bin/component\n", validate.ProtocolMajor, validate.ProtocolMajor)
		if role != contractmanifest.RoleAdapter {
			manifest += "migration_mode: none\nprepare_effects: none\n"
		}
	}
	if adapterID != "" {
		manifest += "adapter_id: " + adapterID + "\n"
	}
	manifest += fmt.Sprintf("os: %s\narch: %s\n", platformOS, arch) + extra
	var archive bytes.Buffer
	gz := gzip.NewWriter(&archive)
	tw := tar.NewWriter(gz)
	files := map[string][]byte{"plugin.yaml": []byte(manifest)}
	if role != contractmanifest.RoleWebUI {
		raw, err := os.ReadFile(executable)
		if err != nil {
			return "", err
		}
		files["bin/component"] = raw
		info, err := buildinfo.ReadFile(executable)
		if err != nil {
			return "", err
		}
		files["build-info"] = []byte(info.String())
	} else {
		files["public/index.html"] = []byte("<!doctype html><title>Fixture</title>")
	}
	for name, raw := range resources {
		files[name] = raw
	}
	for name, raw := range files {
		mode := int64(0o600)
		if name == "bin/component" {
			mode = 0o700
		}
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: mode, Size: int64(len(raw))}); err != nil {
			return "", err
		}
		if _, err := tw.Write(raw); err != nil {
			return "", err
		}
	}
	if err := tw.Close(); err != nil {
		return "", err
	}
	if err := gz.Close(); err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(dir, "package.tar.gz"), archive.Bytes(), 0600); err != nil {
		return "", err
	}
	return filepath.Join(dir, "package.tar.gz"), nil
}

// weatherProfilePackage 打包带真实 schema 资源的天气插件，供配置文件管理路径使用。
func weatherProfilePackage(t *testing.T, schema, version string) string {
	t.Helper()
	dir := t.TempDir()
	source := `package main
import (
 "context"
 "log/slog"
 "os"
 "github.com/AlonaBot/AlonaBot/sdk"
 "github.com/AlonaBot/AlonaBot/sdk/message"
)
func main(){
 p:=sdk.NewPlugin()
 p.OnReady(func(context.Context)error{slog.Info("OnReady");return nil})
 p.Command("city").Handle(func(c *sdk.CommandContext)(message.Content,error){return message.Chain{message.Text(c.Config().String("city"))},nil})
 if err:=sdk.Run(p);err!=nil{slog.Error("weather fixture failed","error",err);os.Exit(1)}}
`
	file, binary := filepath.Join(dir, "main.go"), filepath.Join(dir, "weather")
	if err := os.WriteFile(file, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := buildResourceFixture(binary, file, componentresources.Resources{ConfigSchema: []byte(schema)}, nil); err != nil {
		t.Fatal(err)
	}
	archive, err := writeTestPackage(dir, "weather", "plugin", "", "github.com/example/weather", version, binary, "", map[string][]byte{"plugin_config_schema.json": []byte(schema)})
	if err != nil {
		t.Fatal(err)
	}
	return archive
}

// testManagementPluginData 经认证 API 修改运行中的受管数据，再由真实插件读取。
func testManagementPluginData(t *testing.T) {
	// 1. 启动回环账号和存储插件，准备发命令和调用管理 API 的入口。
	archive, err := pluginkit.Pack(t.Context(), generate.Options{Dir: "../../examples/plugins/configdb"}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	c := startEmptyCore(t, dir, "--listen", "127.0.0.1:0")
	adapter := loopbackPackage(t)
	c.management(t, dir, "", "plugin", "install", adapter, "--yes")
	c.management(t, dir, "", "adapter", "instance", "create", "alonabot-adapter-fixture", "one")
	c.management(t, dir, "", "plugin", "enable", "alonabot-adapter-fixture")
	c.waitFor("fixture instance one started")
	// id 标识本用例安装并检查数据生命周期的存储插件。
	const id = "alonabot-plugin-configdb"
	c.management(t, dir, "", "plugin", "install", archive, "--yes")
	c.management(t, dir, "", "plugin", "enable", id)
	token, err := os.ReadFile(filepath.Join(dir, "admin_token"))
	if err != nil {
		t.Fatal(err)
	}
	api := func(method, path, body string) []byte {
		t.Helper()
		request, err := http.NewRequestWithContext(t.Context(), method, "http://"+c.address()+"/api/v1/plugins/"+id+"/data/"+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(token)))
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		raw, readErr := io.ReadAll(response.Body)
		if err := errors.Join(readErr, response.Body.Close()); err != nil {
			t.Fatal(err)
		}
		if response.StatusCode != http.StatusOK {
			t.Fatalf("%s %s: %d %s", method, path, response.StatusCode, raw)
		}
		return raw
	}
	replies := 0
	pluginRead := func(command, want string) {
		t.Helper()
		path := "/plugins/alonabot-adapter-fixture/deliver?instance=one&user=alice&text=" + url.QueryEscape(command)
		if status, body := fixtureHTTP(t, c, dir, http.MethodPost, path); status != http.StatusNoContent {
			t.Fatalf("deliver: %d %s", status, body)
		}
		replies++
		deadline := time.Now().Add(5 * time.Second)
		for {
			status, body := fixtureHTTP(t, c, dir, http.MethodGet, "/plugins/alonabot-adapter-fixture/sent")
			var sent []string
			if status != http.StatusOK || json.Unmarshal(body, &sent) != nil {
				t.Fatalf("sent: %d %s", status, body)
			}
			if len(sent) >= replies {
				if len(sent) != replies || sent[replies-1] != want {
					t.Fatalf("plugin reply %v, want %s", sent, want)
				}
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("missing reply %s: %s\n%s", want, body, c.log())
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	pluginRead("/note set seed plugin-seed", "Saved seed")
	if raw := api("GET", "tables", ""); !bytes.Contains(raw, []byte(`"name":"configdb_note"`)) {
		t.Fatal(string(raw))
	}
	if raw := api("GET", "tables/configdb_note/rows", ""); !bytes.Contains(raw, []byte(`"value":"plugin-seed"`)) {
		t.Fatal(string(raw))
	}

	// 2. 用管理 API 改写行、KV 和文件，再发命令确认运行中的插件读到了变化。
	raw := api("POST", "tables/configdb_note/rows", `{"values":{"key":"api","value":"initial"}}`)
	var inserted struct {
		RowID int64 `json:"rowid"`
	}
	if err := json.Unmarshal(raw, &inserted); err != nil {
		t.Fatal(err)
	}
	api("PATCH", "tables/configdb_note/rows/"+strconv.FormatInt(inserted.RowID, 10), `{"values":{"value":"api-updated"}}`)
	api("PUT", "kv/topic", `{"text":"kv-api"}`)
	api("PUT", "files/content?path=note.txt", "file-api")
	pluginRead("/note get api", "api: api-updated")
	pluginRead("/note kvget topic", "topic: kv-api")
	pluginRead("/note fileget", "note.txt: file-api")
	raw = api("GET", "tables/configdb_note/rows?where.key=seed", "")
	var seeded struct {
		Rows []struct {
			RowID int64 `json:"rowid"`
		}
	}
	if err := json.Unmarshal(raw, &seeded); err != nil || len(seeded.Rows) != 1 {
		t.Fatalf("seed rows: %s %v", raw, err)
	}
	api("DELETE", "tables/configdb_note/rows/"+strconv.FormatInt(seeded.Rows[0].RowID, 10), "")

	// 3. 读取导出包，核对 SQLite 内容和插件文件都包含刚才的改动。
	raw = api("GET", "export", "")
	exported, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatal(err)
	}
	foundDatabase, foundFile := false, false
	for _, entry := range exported.File {
		if entry.Name != "db.sqlite" && entry.Name != "plugin_data/note.txt" {
			continue
		}
		file, err := entry.Open()
		if err != nil {
			t.Fatal(err)
		}
		content, readErr := io.ReadAll(file)
		if err := errors.Join(readErr, file.Close()); err != nil {
			t.Fatal(err)
		}
		if entry.Name == "plugin_data/note.txt" {
			foundFile = true
			if string(content) != "file-api" {
				t.Fatal(string(content))
			}
			continue
		}
		foundDatabase = true
		snapshot := filepath.Join(t.TempDir(), "db.sqlite")
		if err := os.WriteFile(snapshot, content, 0o600); err != nil {
			t.Fatal(err)
		}
		db, err := sql.Open("sqlite", snapshot)
		if err != nil {
			t.Fatal(err)
		}
		var value string
		if err := db.QueryRow("SELECT value FROM configdb_note WHERE key='api'").Scan(&value); err != nil || value != "api-updated" {
			t.Fatalf("exported row: %s %v", value, err)
		}
		if err := db.QueryRow("SELECT CAST(value AS TEXT) FROM _alonabot_kv WHERE key='topic'").Scan(&value); err != nil || value != "kv-api" {
			t.Fatalf("exported KV: %s %v", value, err)
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if !foundDatabase || !foundFile {
		t.Fatal("export omitted database or plugin file")
	}

	// 4. 清空数据。确认插件仍在运行，表结构与迁移账本仍可读取。
	api("POST", "clear", `{"confirm":true}`)
	for _, table := range []string{"configdb_note", "configdb_startup"} {
		if raw := api("GET", "tables/"+table+"/rows", ""); !bytes.Contains(raw, []byte(`"total":0`)) {
			t.Fatal(string(raw))
		}
	}
	if raw := api("GET", "kv", ""); !bytes.Contains(raw, []byte(`"total":0`)) {
		t.Fatal(string(raw))
	}
	if raw := api("GET", "files", ""); !bytes.Contains(raw, []byte(`"entries":[]`)) {
		t.Fatal(string(raw))
	}
	if raw := api("GET", "tables/_alonabot_migrations/rows", ""); !bytes.Contains(raw, []byte(`"total":2`)) {
		t.Fatal(string(raw))
	}
	if findPackage(t, c, dir, id).State != "Activated" {
		t.Fatal("data management stopped the plugin")
	}
	stopTestCore(t, c)
}
