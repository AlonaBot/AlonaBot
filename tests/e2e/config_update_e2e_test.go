//go:build unix

package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/componentresources"
)

// TestConfigApply 通过真实 Core、SDK 子进程和管理 API 验证配置应用及持久恢复。
func TestConfigApply(t *testing.T) {
	const id = "recovery"
	const schema = `{"greeting":{"type":"string","default":"initial","reload":"hot"},"endpoint":{"type":"string","default":"first"},"token":{"type":"string","secret":true,"reload":"hot"}}`
	pluginSource := strings.Replace(recoveryFixtureSource, `"context"`, `"context"
 "sync/atomic"
 "github.com/AlonaBot/AlonaBot/sdk/config"`, 1)
	pluginSource = strings.Replace(pluginSource, "p:=sdk.NewPlugin()", `p:=sdk.NewPlugin()
 var callbacks atomic.Int32
 var cached atomic.Value
 p.OnConfigChanged(func(ctx context.Context, change config.Change) error {
  if p.Config().String("greeting")!=change.Old.String("greeting"){return fmt.Errorf("old snapshot changed before callback")}
  if change.New.String("greeting")=="reject"{return fmt.Errorf("rejected config with token %s",change.New.String("token"))}
  cached.Store(change.New.String("greeting"));callbacks.Add(1);return nil
 })
 p.HTTP("GET", "/config-info").Permission(request.WebUI).Handle(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
  fmt.Fprintf(w,"%d %s %s %d %v %s",os.Getpid(),p.Config().String("greeting"),p.Config().String("endpoint"),callbacks.Load(),p.Config().String("token")=="fixture-token",cached.Load())
 }))`, 1)
	pluginSource = strings.Replace(pluginSource, "p.OnStart(func(ctx context.Context)error{", "p.OnStart(func(ctx context.Context)error{\n cached.Store(p.Config().String(\"greeting\"))", 1)
	directory := t.TempDir()
	name, executable := filepath.Join(directory, "main.go"), filepath.Join(directory, "component")
	if err := os.WriteFile(name, []byte(pluginSource), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := buildResourceFixture(executable, name, componentresources.Resources{ConfigSchema: []byte(schema)}, nil); err != nil {
		t.Fatal(err)
	}
	manifest := fmt.Sprintf("manifest_version: 1\nid: recovery\nname: Configuration Fixture\nversion: 1.0.0\nsource: github.com/example/recovery\nrole: plugin\nsleep_capable: true\nprotocol_min_major: %d\nprotocol_max_major: %d\nrequired_capabilities: []\nentrypoint: bin/component\nmigration_mode: none\nprepare_effects: managed_db\nos: %s\narch: %s\n", validate.ProtocolMajor, validate.ProtocolMajor, runtime.GOOS, runtime.GOARCH)
	archive, err := writeTestPackage(directory, id, "plugin", "", "github.com/example/recovery", "1.0.0", executable, "", map[string][]byte{
		"plugin.yaml": []byte(manifest), "plugin_config_schema.json": []byte(schema),
	})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	c := startEmptyCore(t, dir, "--listen", "127.0.0.1:0", "--args", "SLEEP_MIN_UPTIME=50ms")
	c.management(t, dir, "", "plugin", "install", archive, "--yes")
	c.management(t, dir, "", "plugin", "enable", id)
	type snapshot struct {
		Generation string          `json:"active_generation"`
		Revision   uint64          `json:"active_revision"`
		Active     map[string]any  `json:"active"`
		Pending    json.RawMessage `json:"pending"`
	}
	type result struct {
		State, Mode  string
		Revision     uint64
		ErrorMessage string `json:"error_message"`
	}
	read := func() snapshot {
		t.Helper()
		status, raw := fixtureHTTP(t, c, dir, "GET", "/api/v3/plugins/recovery/config")
		var value snapshot
		if err := json.Unmarshal(raw, &value); err != nil || status != 200 {
			t.Fatalf("read config: %d %s %v", status, raw, err)
		}
		return value
	}
	patch := func(base snapshot, value string, status int) {
		t.Helper()
		code, raw := fixtureHTTP(t, c, dir, "PATCH", "/api/v3/plugins/recovery/config/pending", fmt.Sprintf(`{"base_generation":%q,"base_revision":%d,"patch":%s}`, base.Generation, base.Revision, value))
		if code != status {
			t.Fatalf("save pending: %d %s; want %d", code, raw, status)
		}
	}
	apply := func(base snapshot, operation string) result {
		t.Helper()
		code, raw := fixtureHTTP(t, c, dir, "POST", "/api/v3/plugins/recovery/config/apply", fmt.Sprintf(`{"operation_id":%q,"base_generation":%q,"base_revision":%d}`, operation, base.Generation, base.Revision))
		var value result
		if err := json.Unmarshal(raw, &value); err != nil || code != 200 || strings.Contains(string(raw), "fixture-token") {
			t.Fatalf("apply config: %d %s %v", code, raw, err)
		}
		return value
	}
	info := func(wantGreeting, wantEndpoint string, revision uint64, callbacks int, token bool) int {
		t.Helper()
		status, raw := fixtureHTTP(t, c, dir, "GET", "/plugins/recovery/config-info")
		var pid int
		var greeting, endpoint, cached string
		var count int
		var hasToken bool
		_, err := fmt.Sscanf(string(raw), "%d %s %s %d %t %s", &pid, &greeting, &endpoint, &count, &hasToken, &cached)
		if status != 200 || err != nil || greeting != wantGreeting || endpoint != wantEndpoint || count != callbacks || hasToken != token || cached != greeting {
			t.Fatalf("runtime info: %d %s %v\n%s", status, raw, err, c.log())
		}
		if config := read(); config.Revision != revision {
			t.Fatalf("active revision: got %d, want %d", config.Revision, revision)
		}
		return pid
	}
	// 无变更应用仍要求运行中的 SDK 接受 Core 的基准修订，且保留配置与回调次数。
	checkRuntimeRevision := func(operation, greeting string) {
		t.Helper()
		base := read()
		patch(base, fmt.Sprintf(`{"greeting":%q}`, greeting), http.StatusOK)
		if same := apply(base, operation); same.State != "applied" || same.Mode != "none" || same.Revision != base.Revision {
			t.Fatalf("runtime rejected revision %d for %s: %+v", base.Revision, operation, same)
		}
	}
	initial := read()
	pid := info("initial", "first", initial.Revision, 0, false)
	patch(initial, `{"greeting":"updated","token":"fixture-token"}`, http.StatusOK)
	hot := apply(initial, "first-hot")
	if hot.State != "applied" || hot.Mode != "hot" || hot.Revision != initial.Revision+1 {
		t.Fatalf("hot result: %+v", hot)
	}
	if nextPID := info("updated", "first", hot.Revision, 1, true); nextPID != pid {
		t.Fatal("hot update restarted the component")
	}
	if again := apply(initial, "first-hot"); again != hot {
		t.Fatalf("duplicate operation: %+v", again)
	}
	info("updated", "first", hot.Revision, 1, true)
	patch(initial, `{"greeting":"stale"}`, http.StatusConflict)
	current := read()
	if current.Generation != initial.Generation || current.Revision != hot.Revision || string(current.Pending) != "null" {
		t.Fatalf("hot snapshot: %+v", current)
	}
	patch(current, `{"greeting":"updated"}`, http.StatusOK)
	if same := apply(current, "same-values"); same.State != "applied" || same.Mode != "none" || same.Revision != hot.Revision {
		t.Fatalf("no-op: %+v", same)
	}
	info("updated", "first", hot.Revision, 1, true)
	patch(current, `{"greeting":"reject"}`, http.StatusOK)
	if failed := apply(current, "rejected"); failed.State != "failed" || failed.Mode != "hot" || !strings.Contains(failed.ErrorMessage, "rejected config with token") {
		t.Fatalf("callback rejection: %+v", failed)
	}
	info("updated", "first", hot.Revision, 1, true)
	fixtureHTTP(t, c, dir, "DELETE", "/api/v3/plugins/recovery/config/pending")
	checkRuntimeRevision("after-rejection", "updated")
	c.management(t, dir, "", "plugin", "restart", id)
	info("updated", "first", hot.Revision, 0, true)
	checkRuntimeRevision("after-restart", "updated")
	c.management(t, dir, "", "plugin", "sleep", id, "100ms")
	if status, raw := fixtureHTTP(t, c, dir, "PUT", "/api/v3/core/sleep", `{"mode":"component_idle","idle_timeout":"100ms"}`); status != http.StatusOK {
		t.Fatalf("enable idle sleep: %d %s", status, raw)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		status, raw := fixtureHTTP(t, c, dir, "GET", "/api/v3/plugins/recovery/runtime")
		var runtime struct{ State string }
		if err := json.Unmarshal(raw, &runtime); err != nil || status != http.StatusOK {
			t.Fatalf("read idle runtime: %d %s %v", status, raw, err)
		}
		if runtime.State == "SUSPENDED" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("component did not suspend: %s\n%s", raw, c.log())
		}
		time.Sleep(20 * time.Millisecond)
	}
	// 休眠期间应用配置会先唤醒组件。
	checkRuntimeRevision("while-suspended", "updated")
	info("updated", "first", hot.Revision, 0, true)
	c.management(t, dir, "", "plugin", "sleep", id, "never")
	stopTestCore(t, c)
	c = startEmptyCore(t, dir, "--listen", "127.0.0.1:0")
	c.waitActivation("recovery")
	info("updated", "first", hot.Revision, 0, true)
	current = read()
	patch(current, `{"greeting":"restarted","endpoint":"second"}`, http.StatusOK)
	restarted := apply(current, "mixed-restart")
	if restarted.State != "applied" || restarted.Mode != "restart" {
		t.Fatalf("restart result: %+v", restarted)
	}
	info("restarted", "second", restarted.Revision, 0, true)
	checkRuntimeRevision("after-mixed-restart", "restarted")
	if next := read(); next.Generation == initial.Generation {
		t.Fatal("restart did not commit a new generation")
	}
	c.management(t, dir, "", "plugin", "rollback", id, initial.Generation, "--yes")
	rolledBack := read()
	info("initial", "first", rolledBack.Revision, 0, false)
	checkRuntimeRevision("after-rollback", "initial")
}
