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
	"github.com/AlonaBot/AlonaBot/internal/shared/componentresources"
)

// TestConfigApply 通过真实 Core、SDK 子进程和管理 API 验证配置应用及持久恢复。
func TestConfigApply(t *testing.T) {
	const id = "recovery"
	const schema = `{"accounts":{"type":"template_list","reload":"hot","templates":{"video":{"items":{"name":{"type":"string"},"key":{"type":"string","secret":true}}}}},"greeting":{"type":"string","default":"initial","reload":"hot"},"mode":{"type":"string","default":"normal","profile":true},"endpoint":{"type":"string","default":"first"},"token":{"type":"string","secret":true,"reload":"hot"}}`
	pluginSource := strings.Replace(recoveryFixtureSource, `"context"`, `"context"
 "sync/atomic"
 "encoding/json"
 "github.com/AlonaBot/AlonaBot/sdk/errcode"
 "github.com/AlonaBot/AlonaBot/sdk/config"`, 1)
	pluginSource = strings.Replace(pluginSource, "p:=sdk.NewPlugin()", `p:=sdk.NewPlugin()
 var callbacks atomic.Int32
 var last atomic.Pointer[config.Change]
 var cached atomic.Value
 p.OnConfigLoad(func(ctx context.Context,raw json.RawMessage)(json.RawMessage,error){
  if err:=p.UpdateConfig().Set("greeting","nested").Apply();errcode.Of(err)!=errcode.FailedPrecondition{return nil,fmt.Errorf("recursive load: %v",err)}
  var input struct{Greeting,Token string}
  if err:=json.Unmarshal(raw,&input);err!=nil{return nil,err}
  switch input.Greeting {
  case "load-error":return nil,fmt.Errorf("invalid credential %s replacing %s", input.Token,p.Config().String("token"))
  case "load-panic":panic(fmt.Sprintf("unexpected credential %s replacing %s",input.Token,p.Config().String("token")))
  }
  return raw,nil
 })
 p.OnConfigChanged(func(ctx context.Context, change config.Change) error {
  if err:=p.UpdateConfig().Set("greeting","nested").Apply();errcode.Of(err)!=errcode.FailedPrecondition{return fmt.Errorf("recursive config update: %v",err)}
  if p.Config().String("greeting")!=change.Old.String("greeting"){return fmt.Errorf("old snapshot changed before callback")}
  if change.New.String("greeting")=="deny-update"{return fmt.Errorf("rejected config with token %s",change.New.String("token"))}
  last.Store(&change);cached.Store(change.New.String("greeting"));callbacks.Add(1);return nil
 })
 p.Command("writeback").Handle(func(c *sdk.CommandContext)error{
  if err:=p.UpdateConfig(c).Set("greeting","command").Apply();err!=nil{return err}
  if c.Config().String("greeting")=="restarted" && p.Config().String("greeting")=="command"{slog.Info("command config update committed")}
  return nil
 })
 p.Command("profilewrite").Handle(func(c *sdk.CommandContext)error{
  if p.Config(c).String("mode")!=c.Config().String("mode"){return fmt.Errorf("profile read mismatch")}
  if err:=p.UpdateConfig(c).Set("mode","turbo").Set("greeting","mixed-global").Apply();err!=nil{return err}
  if c.Config().String("mode")=="normal" && p.Config(c).String("mode")=="normal" && p.Config().String("mode")=="normal" && p.Config().String("greeting")=="mixed-global" {
   slog.Info("profile mixed update committed")
  }
  return nil
 })
 p.Command("profilereset").Handle(func(c *sdk.CommandContext)error{
  if p.Config(c).String("mode")!="turbo"{return fmt.Errorf("unexpected mode %q",p.Config(c).String("mode"))}
  if err:=p.UpdateConfig(c).Reset("mode").Apply();err!=nil{return err}
  slog.Info("profile reset committed")
  return nil
 })
 p.HTTP("POST", "/self-config").Permission(request.WebUI).Handle(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
  var patch map[string]any
  if err:=json.NewDecoder(r.Body).Decode(&patch);err!=nil{http.Error(w,err.Error(),400);return}
  before:=last.Load()
  var err error
  if r.URL.Query().Has("stale") {
   err=p.UpdateConfig().Set("accounts",before.Old.TemplateList("accounts")).Apply()
  } else {
   u:=p.UpdateConfig(r.URL.Query().Get("profile"))
   for k,v:=range patch { u.Set(k,v) }
   err=u.Apply()
  }
  if err!=nil{http.Error(w,err.Error(),409);return}
  base:=p.Config()
  rows:=base.TemplateList("accounts")
  if len(rows)!=1 || base.String("endpoint")!="second" {http.Error(w,"wrong snapshot",500);return}
  after:=last.Load()
  var paths []string
  if before!=after {paths=after.ChangedPaths}
  fmt.Fprintf(w,"%d %t %v %s %t",after.Revision,before!=after,paths,rows[0].String("name"),rows[0].String("key")=="fixture-key")
 }))
 p.HTTP("GET", "/config-info").Permission(request.WebUI).Handle(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
  if preset:=r.URL.Query().Get("preset"); preset!="" {
   fmt.Fprintf(w,"%s",p.Config(preset).String("mode"))
   return
  }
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
		status, raw := fixtureHTTP(t, c, dir, "GET", "/api/v1/plugins/recovery/config")
		var value snapshot
		if err := json.Unmarshal(raw, &value); err != nil || status != 200 {
			t.Fatalf("read config: %d %s %v", status, raw, err)
		}
		return value
	}
	patch := func(base snapshot, value string, status int) {
		t.Helper()
		code, raw := fixtureHTTP(t, c, dir, "PATCH", "/api/v1/plugins/recovery/config/pending", fmt.Sprintf(`{"base_generation":%q,"base_revision":%d,"patch":%s}`, base.Generation, base.Revision, value))
		if code != status {
			t.Fatalf("save pending: %d %s; want %d", code, raw, status)
		}
	}
	apply := func(base snapshot, operation string) result {
		t.Helper()
		code, raw := fixtureHTTP(t, c, dir, "POST", "/api/v1/plugins/recovery/config/apply", fmt.Sprintf(`{"operation_id":%q,"base_generation":%q,"base_revision":%d}`, operation, base.Generation, base.Revision))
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
	patch(current, `{"greeting":"deny-update"}`, http.StatusOK)
	if failed := apply(current, "rejected"); failed.State != "failed" || failed.Mode != "hot" || !strings.Contains(failed.ErrorMessage, "rejected config with token") {
		t.Fatalf("callback rejection: %+v", failed)
	}
	info("updated", "first", hot.Revision, 1, true)
	fixtureHTTP(t, c, dir, "DELETE", "/api/v1/plugins/recovery/config/pending")
	checkRuntimeRevision("after-rejection", "updated")
	c.management(t, dir, "", "plugin", "restart", id)
	info("updated", "first", hot.Revision, 0, true)
	checkRuntimeRevision("after-restart", "updated")
	c.management(t, dir, "", "plugin", "sleep", id, "100ms")
	if status, raw := fixtureHTTP(t, c, dir, "PUT", "/api/v1/core/sleep", `{"mode":"component_idle","idle_timeout":"100ms"}`); status != http.StatusOK {
		t.Fatalf("enable idle sleep: %d %s", status, raw)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		status, raw := fixtureHTTP(t, c, dir, "GET", "/api/v1/plugins/recovery/runtime")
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
	// 插件的 HTTP handler 在原进程内同步写回，回调重入必须立即失败。
	self := func(query, body string, status int, want string) {
		t.Helper()
		code, raw := fixtureHTTP(t, c, dir, "POST", "/plugins/recovery/self-config"+query, body)
		if code != status || !strings.Contains(string(raw), want) || strings.Contains(string(raw), "fixture-key") || strings.Contains(string(raw), "fixture-token") {
			t.Fatalf("self config: %d %s, want %d %s", code, raw, status, want)
		}
	}
	revision := restarted.Revision
	self("", `{"accounts":[{"video":{"name":"one","key":"fixture-key"}}]}`, 200, fmt.Sprintf("%d true [accounts] one true", revision+1))
	if active := read(); active.Revision != revision+1 || strings.Contains(fmt.Sprint(active.Active), "fixture-key") || !strings.Contains(fmt.Sprint(active.Active["accounts"]), "$secret_set:true") {
		t.Fatalf("unmasked or missing secret: %+v", active)
	}
	self("", `{"accounts":42}`, 409, "ERROR_CODE_INVALID_ARGUMENT")
	self("", `{"endpoint":"third"}`, 409, "requires a restart")
	self("", `{"greeting":"deny-update","token":"fixture-token-new"}`, 409, "rejected config with token [redacted]")
	self("", `{"greeting":"load-error","token":"rotation-sample-A"}`, 409, "OnConfigLoad rejected")
	self("", `{"greeting":"load-panic","token":""}`, 409, "OnConfigLoad rejected")
	c.waitFor("OnConfigLoad rejected the configuration")
	c.waitFor("Recovered a panic in OnConfigLoad")
	if strings.Contains(c.log(), "fixture-token") || strings.Contains(c.log(), "rotation-sample-A") {
		t.Fatal("rejected secret logged")
	}
	c.management(t, dir, "", "plugin", "restart", id)
	self("", `{"accounts":[{"video":{"key":{"$secret_set":true}}}]}`, 409, "ERROR_CODE_INVALID_ARGUMENT")
	self("", `{"accounts":[{"video":{"name":"two"}}]}`, 200, fmt.Sprintf("%d true [accounts] two true", revision+2))
	self("?stale", `{}`, 409, "ERROR_CODE_FAILED_PRECONDITION")
	self("", `{"accounts":[{"video":{"name":"two"}}]}`, 200, fmt.Sprintf("%d false [] two true", revision+2))
	self("", `{"accounts":[{"video":{"name":"two","key":""}}]}`, 200, fmt.Sprintf("%d true [accounts] two false", revision+3))
	if active := read(); active.Revision != revision+3 || !strings.Contains(fmt.Sprint(active.Active["accounts"]), "$secret_set:false") {
		t.Fatalf("secret not cleared: %+v", active)
	}
	patch(read(), `{"greeting":"draft"}`, 200)
	self("", `{"greeting":"conflict"}`, 409, "pending edits")
	if !strings.Contains(string(read().Pending), "draft") {
		t.Fatal("pending edit lost")
	}
	fixtureHTTP(t, c, dir, "DELETE", "/api/v1/plugins/recovery/config/pending")
	// 聊天命令通过插件会话写回，当前 handler 继续读取派发时的配置。
	c.management(t, dir, "", "plugin", "install", loopbackPackage(t), "--yes")
	c.management(t, dir, "", "adapter", "instance", "create", "alonabot-adapter-fixture", "one")
	c.management(t, dir, "", "plugin", "enable", "alonabot-adapter-fixture")
	c.waitFor("fixture instance one started")
	if code, raw := fixtureHTTP(t, c, dir, http.MethodPost, "/plugins/alonabot-adapter-fixture/deliver?instance=one&user=alice&text=%2Fwriteback"); code != http.StatusNoContent {
		t.Fatalf("deliver command: %d %s", code, raw)
	}
	c.waitFor("command config update committed")
	if active := read(); active.Revision != revision+4 || active.Active["greeting"] != "command" {
		t.Fatalf("command update: %+v", active)
	}
	// 创建插件独立配置方案并让两个非默认配置文件共用，验证混合字段自动分流、共享生效、Reset 与删除回退默认。
	code, presetRaw := fixtureHTTP(t, c, dir, http.MethodPost, "/api/v1/plugins/recovery/presets", `{"name":"fast"}`)
	if code != http.StatusCreated && code != http.StatusOK {
		t.Fatalf("create preset: %d %s", code, presetRaw)
	}
	var createdPreset struct{ ID string }
	if err := json.Unmarshal(presetRaw, &createdPreset); err != nil || createdPreset.ID == "" {
		t.Fatalf("parse created preset: %s %v", presetRaw, err)
	}
	code, createdRaw := fixtureHTTP(t, c, dir, http.MethodPost, "/api/v1/profiles", `{"name":"news","color":"teal"}`)
	if code != http.StatusCreated && code != http.StatusOK {
		t.Fatalf("create profile: %d %s", code, createdRaw)
	}
	var created struct{ ID string }
	if err := json.Unmarshal(createdRaw, &created); err != nil || created.ID == "" {
		t.Fatalf("parse created profile: %s %v", createdRaw, err)
	}
	code, secondRaw := fixtureHTTP(t, c, dir, http.MethodPost, "/api/v1/profiles", `{"name":"tech","color":"navy"}`)
	if code != http.StatusCreated && code != http.StatusOK {
		t.Fatalf("create second profile: %d %s", code, secondRaw)
	}
	var second struct{ ID string }
	if err := json.Unmarshal(secondRaw, &second); err != nil || second.ID == "" {
		t.Fatalf("parse second profile: %s %v", secondRaw, err)
	}
	for _, pid := range []string{created.ID, second.ID} {
		if code, raw := fixtureHTTP(t, c, dir, http.MethodPatch, "/api/v1/profiles/"+pid+"/plugins/recovery", fmt.Sprintf(`{"preset_id":%q}`, createdPreset.ID)); code != http.StatusOK {
			t.Fatalf("bind preset to %s: %d %s", pid, code, raw)
		}
	}
	if code, raw := fixtureHTTP(t, c, dir, http.MethodPut, "/api/v1/profiles/assignments/instances/one", fmt.Sprintf(`{"profile":%q}`, created.ID)); code != http.StatusOK && code != http.StatusNoContent {
		t.Fatalf("assign instance profile: %d %s", code, raw)
	}
	if code, raw := fixtureHTTP(t, c, dir, http.MethodPost, "/plugins/alonabot-adapter-fixture/deliver?instance=one&user=alice&text=%2Fprofilewrite"); code != http.StatusNoContent {
		t.Fatalf("deliver profilewrite: %d %s", code, raw)
	}
	c.waitFor("profile mixed update committed")
	if active := read(); active.Revision != revision+5 || active.Active["greeting"] != "mixed-global" || active.Active["mode"] != "normal" {
		t.Fatalf("mixed profile update corrupted default: %+v", active)
	}
	// 切到共用同一方案的第二个配置文件，直接读取共享更新并执行 Reset。
	if code, raw := fixtureHTTP(t, c, dir, http.MethodPut, "/api/v1/profiles/assignments/instances/one", fmt.Sprintf(`{"profile":%q}`, second.ID)); code != http.StatusOK && code != http.StatusNoContent {
		t.Fatalf("assign second profile: %d %s", code, raw)
	}
	if code, raw := fixtureHTTP(t, c, dir, http.MethodPost, "/plugins/alonabot-adapter-fixture/deliver?instance=one&user=alice&text=%2Fprofilereset"); code != http.StatusNoContent {
		t.Fatalf("deliver profilereset: %d %s", code, raw)
	}
	c.waitFor("profile reset committed")
	if code, raw := fixtureHTTP(t, c, dir, http.MethodGet, "/plugins/recovery/config-info?preset="+createdPreset.ID); code != http.StatusOK || string(raw) != "normal" {
		t.Fatalf("preset mode after reset: %d %q, want normal", code, raw)
	}
	// 通过显式 preset ID 字符串直接写入命名方案覆盖（无需重启或热更新标记）。
	self("?profile="+createdPreset.ID, `{"mode":"by-id"}`, 200, fmt.Sprintf("%d false [] two false", revision+5))
	if code, raw := fixtureHTTP(t, c, dir, http.MethodGet, "/plugins/recovery/config-info?preset="+createdPreset.ID); code != http.StatusOK || string(raw) != "by-id" {
		t.Fatalf("preset mode after by-id write: %d %q, want by-id", code, raw)
	}
	// 删除被两个配置文件引用的方案，两者自动回退到默认方案（preset_id 为空）。
	if code, raw := fixtureHTTP(t, c, dir, http.MethodDelete, "/api/v1/plugins/recovery/presets/"+createdPreset.ID); code != http.StatusOK && code != http.StatusNoContent {
		t.Fatalf("delete preset: %d %s", code, raw)
	}
	for _, pid := range []string{created.ID, second.ID} {
		code, raw := fixtureHTTP(t, c, dir, http.MethodGet, "/api/v1/profiles/"+pid+"/plugins")
		if code != http.StatusOK {
			t.Fatalf("list profile plugins: %d %s", code, raw)
		}
		var list []struct {
			PluginID string `json:"plugin_id"`
			PresetID string `json:"preset_id"`
		}
		if err := json.Unmarshal(raw, &list); err != nil {
			t.Fatalf("parse profile plugins: %v", err)
		}
		for _, item := range list {
			if item.PluginID == "recovery" && item.PresetID != "" {
				t.Fatalf("profile %s did not fallback to default after preset delete: %+v", pid, item)
			}
		}
	}
	c.management(t, dir, "", "plugin", "rollback", id, initial.Generation, "--yes")
	rolledBack := read()
	info("initial", "first", rolledBack.Revision, 0, false)
	checkRuntimeRevision("after-rollback", "initial")
}
