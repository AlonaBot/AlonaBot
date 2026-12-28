package tools_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AlonaBot/AlonaBot/contracts/adapterops"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/api/access"
	"github.com/AlonaBot/AlonaBot/internal/api/profiles"
	"github.com/AlonaBot/AlonaBot/internal/api/tools"
	"github.com/AlonaBot/AlonaBot/internal/core/auth"
	"github.com/AlonaBot/AlonaBot/internal/core/buttons"
	records "github.com/AlonaBot/AlonaBot/internal/core/component/catalog"
	"github.com/AlonaBot/AlonaBot/internal/core/component/slots"
	"github.com/AlonaBot/AlonaBot/internal/core/config/apply"
	"github.com/AlonaBot/AlonaBot/internal/core/host"
	corepolicy "github.com/AlonaBot/AlonaBot/internal/core/policy"
	coreprofile "github.com/AlonaBot/AlonaBot/internal/core/profile"
	"github.com/AlonaBot/AlonaBot/internal/core/profile/edit"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/core/state/profile"
	"github.com/AlonaBot/AlonaBot/internal/core/tool"
	"github.com/AlonaBot/AlonaBot/internal/core/tool/policies"
	"github.com/AlonaBot/AlonaBot/internal/shared/concurrent"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
	"google.golang.org/protobuf/proto"
)

// TestToolPolicyIdentities 验证管理目录身份与真实状态库中的独立配置文件覆盖。
func TestToolPolicyIdentities(t *testing.T) {
	// 1. 管理 HTTP 与固定确认服务共享目录和临时 SQLite。
	dir := t.TempDir()
	store, err := state.Open(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	if err := store.Component.AddInstall(t.Context(), component.Install{PluginID: "demo", Role: component.RolePlugin, BuildDigest: []byte{}}); err != nil {
		t.Fatal(err)
	}
	token, err := auth.InitToken(t.Context(), store.Admin, dir)
	if err != nil {
		t.Fatal(err)
	}
	routes := router.New(router.Options{})
	catalog := tool.New(store, routes, coreprofile.Reader{Store: store}, nil)
	authentication := auth.New(store.Admin, time.Now, &url.URL{Scheme: "http", Host: "localhost"}, dir)
	handler := toolHandler(store, routes, catalog, authentication)
	request := func(method, path, body string) []byte {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body.String())
		}
		return w.Body.Bytes()
	}
	// path 指向全局工具策略管理入口，与具体 Profile 的入口区分。
	const path = "/api/v1/tools/policies"
	if raw := request(http.MethodGet, path, ""); strings.TrimSpace(string(raw)) != `{"policies":[]}` {
		t.Fatalf("empty directory: %s", raw)
	}
	declarations := make([]*pb.RouteDescriptor, 0, 2)
	for _, name := range []string{"echo", "shared"} {
		declarations = append(declarations, &pb.RouteDescriptor{
			RouteId: validate.ToolRoutePrefix + name, Kind: pb.RouteKind_ROUTE_KIND_TOOL,
			Spec: &pb.RouteDescriptor_Tool{Tool: &pb.ToolSpec{
				Name: name, DefaultPolicy: pb.ToolPolicy_TOOL_POLICY_ALLOW, Effect: pb.ToolEffect_TOOL_EFFECT_READ_ONLY,
			}},
		})
	}
	routes.Attach(router.FromInstance(&host.Instance{PluginID: "demo", Routes: declarations}), router.Caller{PluginID: "demo"})
	mux := router.NewMux()
	catalog.RegisterInvoke(mux, tool.InvokeOptions{Buttons: buttons.New(store.Button, time.Now, time.Minute, nil)})
	for _, operation := range []struct {
		name   string
		effect pb.ToolEffect
	}{{"mcp/fs/write", pb.ToolEffect_TOOL_EFFECT_DESTRUCTIVE}, {"shared", pb.ToolEffect_TOOL_EFFECT_WRITE}} {
		message := &pb.ToolConfirmRequest{Operation: operation.name, Effect: operation.effect}
		encoded, err := proto.Marshal(message)
		if err != nil {
			t.Fatal(err)
		}
		result := mux.For(router.Caller{PluginID: "demo"})(t.Context(), &wire.Inbound{
			Target: wire.ServiceToolConfirm, ParentCallID: 1, ParentAttach: &router.Invocation{},
			Payload: wire.Payload{Encoding: pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF, SchemaID: validate.SchemaID(message), SchemaVersion: 1, Bytes: encoded},
		})
		if result.Err != nil {
			t.Fatalf("confirmation: %v", result.Err)
		}
	}
	request(http.MethodPut, path, `{"items":[{"plugin_id":"demo","service":"mcp/fs/write","policy":"deny"},{"plugin_id":"demo","service":"shared","policy":"deny"},{"plugin_id":"demo","service":"stale","policy":"allow"}]}`)

	// 2. 四类完整名各占一行；重复读取保持身份顺序与既有合并值。
	type policyRow struct {
		PluginID   string   `json:"plugin_id"`
		Service    string   `json:"service"`
		Identities []string `json:"identities"`
		Default    string   `json:"default"`
		Override   string   `json:"override"`
		Effect     string   `json:"effect"`
	}
	check := func(want []policyRow) {
		t.Helper()
		raw := request(http.MethodGet, path, "")
		var result struct {
			Policies []policyRow `json:"policies"`
		}
		if err := json.Unmarshal(raw, &result); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(result.Policies, want) {
			t.Fatalf("directory: %s, want %+v", raw, want)
		}
	}
	want := []policyRow{
		{"demo", "echo", []string{"tool"}, "allow", "inherit", "read_only"},
		{"demo", "mcp/fs/write", []string{"operation"}, "allow", "deny", "destructive"},
		{"demo", "shared", []string{"tool", "operation"}, "allow", "deny", "write"},
		{"demo", "stale", []string{}, "unknown", "allow", "unspecified"},
	}
	check(want)
	check(want)

	// 3. default 与全局策略使用相同键；非默认配置文件保留独立身份。
	const defaultPath = "/api/v1/profiles/default/tools"
	request(http.MethodPut, defaultPath, `{"items":[{"tool":"demo/shared","policy":"confirm"},{"operation":{"plugin_id":"demo","name":"shared"},"policy":"confirm"}]}`)
	want[2].Override = "confirm"
	check(want)
	if raw := request(http.MethodGet, defaultPath, ""); !strings.Contains(string(raw), `"operation":{"plugin_id":"demo","name":"shared"},"policy":"confirm"`) ||
		!strings.Contains(string(raw), `"tool":"demo/shared","policy":"confirm"`) {
		t.Fatalf("shared default override: %s", raw)
	}

	if err := store.Profile.Create(t.Context(), profile.Profile{ID: "other", Name: "Other"}, "", nil); err != nil {
		t.Fatal(err)
	}
	// profilePath 固定覆盖策略所属的 Profile，避免测试误改默认策略。
	const profilePath = "/api/v1/profiles/other/tools"
	request(http.MethodPut, profilePath, `{"items":[{"tool":"demo/shared","policy":"allow"},{"operation":{"plugin_id":"demo","name":"shared"},"policy":"deny"}]}`)
	request(http.MethodPut, defaultPath, `{"items":[{"operation":{"plugin_id":"demo","name":"shared"},"policy":"inherit"}]}`)
	want[2].Override = "inherit"
	check(want)

	routes.Detach("demo")
	check([]policyRow{
		{"demo", "mcp/fs/write", []string{}, "unknown", "deny", "unspecified"},
		{"demo", "stale", []string{}, "unknown", "allow", "unspecified"},
	})
	if raw := request(http.MethodGet, profilePath, ""); strings.TrimSpace(string(raw)) != `{"items":[{"operation":{"plugin_id":"demo","name":"shared"},"policy":"deny"},{"tool":"demo/shared","policy":"allow"}]}` {
		t.Fatalf("independent profile identities: %s", raw)
	}
}

// TestAdapterActionPoliciesAcrossProfiles 通过已认证的管理 HTTP 请求验证全局与 Profile 独立写入，
// 并锁定同名动作跨版本共享策略、拒绝其他平台动作的行为。
func TestAdapterActionPoliciesAcrossProfiles(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	store, err := state.Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	// owner 固定平台动作所属的适配器组件。
	const owner = "alonabot-adapter-loop"
	if err := store.Component.AddInstall(ctx, component.Install{PluginID: owner, Role: component.RoleAdapter, AdapterID: "loop", BuildDigest: []byte{}}); err != nil {
		t.Fatal(err)
	}
	if err := store.Profile.Create(ctx, profile.Profile{ID: "restricted", Name: "Restricted"}, "", nil); err != nil {
		t.Fatal(err)
	}

	// 1. 由冻结的 Adapter 声明生成目录，会改动内容的动作默认禁用。
	token, err := auth.InitToken(ctx, store.Admin, dir)
	if err != nil {
		t.Fatal(err)
	}
	routes := router.New(router.Options{})
	catalog := tool.New(store, routes, coreprofile.Reader{Store: store}, nil)
	catalog.SetAdapterDescriptors(func(string) *pb.AdapterDescriptor {
		return &pb.AdapterDescriptor{AdapterId: "loop", Actions: []*pb.ActionDeclaration{
			{Name: "loop.mute", Version: 1, Effect: pb.ToolEffect_TOOL_EFFECT_DESTRUCTIVE},
			{Name: "loop.mute", Version: 2, Effect: pb.ToolEffect_TOOL_EFFECT_UNSPECIFIED},
		}}
	})
	authentication := auth.New(store.Admin, time.Now, &url.URL{Scheme: "http", Host: "localhost"}, dir)
	handler := toolHandler(store, routes, catalog, authentication)
	request := func(method, path string, body any, status int) string {
		t.Helper()
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest(method, path, strings.NewReader(string(raw)))
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	// path 指向全局工具策略管理入口，与具体 Profile 的入口区分。
	const path = "/api/v1/tools/policies"
	// key 是权限页和确认提示共用的动作键。
	const key = "adapter.action/loop.mute"
	rows, err := catalog.Policies(ctx)
	if err != nil || len(rows) != 1 {
		t.Fatalf("policies=%+v error=%v", rows, err)
	}
	row := rows[0]
	if row.PluginID != owner || row.Service != key || row.Effect != pb.ToolEffect_TOOL_EFFECT_DESTRUCTIVE || row.Default != pb.ToolPolicy_TOOL_POLICY_DENY || !reflect.DeepEqual(row.Identities, []string{"operation"}) {
		t.Fatalf("unexpected action policy: %+v", row)
	}

	// 2. 同名动作共用全局拒绝和指定 Profile 的确认策略。
	request(http.MethodPut, path, map[string]string{"plugin_id": owner, "service": key, "policy": "deny"}, http.StatusOK)
	// profilePath 固定覆盖策略所属的 Profile，避免测试误改默认策略。
	const profilePath = "/api/v1/profiles/restricted/tools"
	item := coreprofile.ToolPolicy{Operation: &coreprofile.Operation{PluginID: owner, Name: key}, Policy: "confirm"}
	request(http.MethodPut, profilePath, coreprofile.ToolPolicies{Items: []coreprofile.ToolPolicy{item}}, http.StatusOK)
	if got := request(http.MethodGet, profilePath, nil, http.StatusOK); !strings.Contains(got, key) || !strings.Contains(got, "confirm") {
		t.Fatalf("unexpected profile action policies: %s", got)
	}
	bad := coreprofile.ToolPolicy{Operation: &coreprofile.Operation{PluginID: owner, Name: adapterops.ActionOperation("other.mute")}, Policy: "allow"}
	request(http.MethodPut, profilePath, coreprofile.ToolPolicies{Items: []coreprofile.ToolPolicy{bad}}, http.StatusBadRequest)
	rows, err = catalog.Policies(ctx)
	if err != nil || len(rows) != 1 || rows[0].Override != pb.ToolPolicy_TOOL_POLICY_DENY {
		t.Fatalf("unexpected global policy: %+v error=%v", rows, err)
	}
}

// TestToolPolicyUserPermissions 验证工具全局用户权限的读写、部分字段合并与非法输入拒绝。
func TestToolPolicyUserPermissions(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	store, err := state.Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	if err := store.Component.AddInstall(ctx, component.Install{PluginID: "demo", Role: component.RolePlugin, BuildDigest: []byte{}}); err != nil {
		t.Fatal(err)
	}
	token, err := auth.InitToken(ctx, store.Admin, dir)
	if err != nil {
		t.Fatal(err)
	}
	routes := router.New(router.Options{})
	routes.Attach(router.FromInstance(&host.Instance{PluginID: "demo", Routes: []*pb.RouteDescriptor{
		{
			RouteId: validate.ToolRoutePrefix + "open", Kind: pb.RouteKind_ROUTE_KIND_TOOL,
			Permission: &pb.Permission{Node: &pb.Permission_Caller{Caller: &pb.CallerPermission{Match: &pb.CallerPermission_Any{Any: true}}}},
			Spec: &pb.RouteDescriptor_Tool{Tool: &pb.ToolSpec{
				Name: "open", DefaultPolicy: pb.ToolPolicy_TOOL_POLICY_ALLOW, Effect: pb.ToolEffect_TOOL_EFFECT_READ_ONLY,
			}},
		},
		{
			RouteId: validate.ToolRoutePrefix + "install", Kind: pb.RouteKind_ROUTE_KIND_TOOL,
			Permission: &pb.Permission{Node: &pb.Permission_All{All: &pb.PermissionGroup{Children: []*pb.Permission{
				{Node: &pb.Permission_Caller{Caller: &pb.CallerPermission{Match: &pb.CallerPermission_Any{Any: true}}}},
				{Node: &pb.Permission_User{User: "admin"}},
			}}}},
			Spec: &pb.RouteDescriptor_Tool{Tool: &pb.ToolSpec{
				Name: "install", DefaultPolicy: pb.ToolPolicy_TOOL_POLICY_ALLOW, Effect: pb.ToolEffect_TOOL_EFFECT_WRITE,
			}},
		},
	}}), router.Caller{PluginID: "demo"})
	catalog := tool.New(store, routes, coreprofile.Reader{Store: store}, nil)
	authentication := auth.New(store.Admin, time.Now, &url.URL{Scheme: "http", Host: "localhost"}, dir)
	handler := toolHandler(store, routes, catalog, authentication)
	call := func(method, path, body string, status int) []byte {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s: got %d want %d body=%s", method, path, w.Code, status, w.Body.String())
		}
		return w.Body.Bytes()
	}

	const path = "/api/v1/tools/policies"
	type policyRow struct {
		PluginID            string          `json:"plugin_id"`
		Service             string          `json:"service"`
		Override            string          `json:"override"`
		Permissions         []string        `json:"permissions"`
		DeclaredPermission  json.RawMessage `json:"declared_permission"`
		EffectivePermission json.RawMessage `json:"effective_permission"`
	}
	readRows := func() map[string]policyRow {
		t.Helper()
		var body struct {
			Policies []policyRow `json:"policies"`
		}
		if err := json.Unmarshal(call(http.MethodGet, path, "", http.StatusOK), &body); err != nil {
			t.Fatal(err)
		}
		out := make(map[string]policyRow, len(body.Policies))
		for _, row := range body.Policies {
			out[row.Service] = row
		}
		return out
	}

	// 1. 仅设置权限不改变策略；再仅设置策略时保留已有权限；权限列表按字典序存储。
	call(http.MethodPut, path, `{"plugin_id":"demo","service":"open","permissions":["onebot11.group_owner","admin"]}`, http.StatusOK)
	call(http.MethodPut, path, `{"plugin_id":"demo","service":"open","policy":"confirm"}`, http.StatusOK)
	call(http.MethodPut, path, `{"plugin_id":"demo","service":"install","permissions":["onebot11.group_owner"]}`, http.StatusOK)
	rows := readRows()
	if rows["open"].Override != "confirm" || !reflect.DeepEqual(rows["open"].Permissions, []string{"admin", "onebot11.group_owner"}) {
		t.Fatalf("unexpected open row: %+v", rows["open"])
	}
	if string(rows["install"].DeclaredPermission) != `{"user":"admin"}` || !strings.Contains(string(rows["install"].EffectivePermission), `"all"`) {
		t.Fatalf("install effective permission should AND declared admin with extra: %+v", rows["install"])
	}

	// 2. 通过默认 Profile 修改策略不清空全局权限；传 null 或空数组可清除权限限制。
	call(http.MethodPut, "/api/v1/profiles/default/tools", `{"items":[{"tool":"demo/open","policy":"allow"}]}`, http.StatusOK)
	rows = readRows()
	if rows["open"].Override != "allow" || !reflect.DeepEqual(rows["open"].Permissions, []string{"admin", "onebot11.group_owner"}) {
		t.Fatalf("default profile write cleared permissions: %+v", rows["open"])
	}
	call(http.MethodPut, path, `{"plugin_id":"demo","service":"open","permissions":null}`, http.StatusOK)
	rows = readRows()
	if rows["open"].Override != "allow" || rows["open"].Permissions != nil {
		t.Fatalf("clearing permissions should preserve policy: %+v", rows["open"])
	}

	// 3. 缺少修改字段、非法权限名或重复权限名均拒绝。
	call(http.MethodPut, path, `{"plugin_id":"demo","service":"open"}`, http.StatusBadRequest)
	call(http.MethodPut, path, `{"plugin_id":"demo","service":"open","permissions":["Invalid!"]}`, http.StatusBadRequest)
	call(http.MethodPut, path, `{"plugin_id":"demo","service":"open","permissions":["admin","admin"]}`, http.StatusBadRequest)
}

// TestBatchCommandPolicies 验证 PUT /api/v1/commands/policies 跨组件原子提交与整批回滚行为。
func TestBatchCommandPolicies(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	store, err := state.Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	for _, id := range []string{"alpha", "beta"} {
		if err := store.Component.AddInstall(ctx, component.Install{PluginID: id, Role: component.RolePlugin, BuildDigest: []byte{}}); err != nil {
			t.Fatal(err)
		}
	}
	token, err := auth.InitToken(ctx, store.Admin, dir)
	if err != nil {
		t.Fatal(err)
	}
	routes := router.New(router.Options{})
	policies := corepolicy.New(store)
	changes := 0
	policies.SetCommandsChanged(func() { changes++ })
	authentication := auth.New(store.Admin, time.Now, &url.URL{Scheme: "http", Host: "localhost"}, dir)
	endpoints := http.NewServeMux()
	reader := &records.Reader{Records: store.Component}
	locks := &concurrent.KeyedLock[string]{}
	batch := &corepolicy.CommandBatch{Catalog: reader, Locks: locks, CatalogLock: new(sync.Mutex), Policy: policies}
	(&access.Handler{Store: store, Policy: policies, Router: routes, Catalog: reader, Locks: locks, Commands: batch}).RegisterPolicies(endpoints)
	handler := authentication.Require(endpoints)
	call := func(method, path, body string, status int) []byte {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s: got %d want %d body=%s", method, path, w.Code, status, w.Body.String())
		}
		return w.Body.Bytes()
	}

	const batchPath = "/api/v1/commands/policies"
	call(http.MethodPut, batchPath, `{"items":[{"plugin_id":"alpha","scope":{"kind":"route","route_id":"cmd.ping"},"permissions":["admin"],"enabled":false},{"plugin_id":"beta","scope":{"kind":"route","route_id":"cmd.help"},"permissions":["chat_admin"],"enabled":true}]}`, http.StatusOK)
	if changes != 1 {
		t.Fatalf("expected single commandsChanged notification, got %d", changes)
	}

	// 锁按 ID 排序去重，错误仍按原顺序报告。缺失组件先于同项中的无效作用域。
	failed := call(http.MethodPut, batchPath, `{"items":[{"plugin_id":"beta","scope":{"kind":"plugin"}},{"plugin_id":"absent","scope":{"kind":"invalid"}},{"plugin_id":"beta","scope":{"kind":"plugin"}}]}`, http.StatusBadRequest)
	if !bytes.Contains(failed, []byte("items[1]")) || bytes.Contains(failed, []byte("unknown command scope")) || changes != 1 {
		t.Fatalf("unexpected batch error or notification: %s, changes=%d", failed, changes)
	}

	// 任一项不合法时整批拒绝，已有覆盖保持不变。
	call(http.MethodPut, batchPath, `{"items":[{"plugin_id":"alpha","scope":{"kind":"route","route_id":"cmd.ping"},"permissions":[],"enabled":true},{"plugin_id":"beta","scope":{"kind":"route","route_id":"cmd.help"},"permissions":["Invalid!"],"enabled":true}]}`, http.StatusBadRequest)
	overrides, err := policies.CommandOverrides(ctx, "alpha")
	if err != nil {
		t.Fatal(err)
	}
	list, err := overrides.List()
	if err != nil || len(list) != 1 || !reflect.DeepEqual(list[0].Override.Permissions, []string{"admin"}) || list[0].Override.Enabled == nil || *list[0].Override.Enabled {
		t.Fatalf("unexpected alpha overrides after failed batch: %+v err=%v", list, err)
	}
}

func toolHandler(store *state.Store, routes *router.Router, catalog *tool.Catalog, authentication *auth.Auth) http.Handler {
	mux := http.NewServeMux()
	locks := &concurrent.KeyedLock[string]{}
	var catalogLock sync.Mutex
	editor := &policies.Editor{Store: store, Tools: catalog, Locks: locks, CatalogLock: &catalogLock, Catalog: &records.Reader{Records: store.Component}}
	(&tools.Handler{Tools: catalog, Policies: editor}).Register(mux)
	registry := slots.NewRegistry(store, "", nil)
	config := &apply.Editor{Store: store, Catalog: editor.Catalog, Projection: registry, CodeConfig: registry.CodeConfig}
	(&profiles.HTTPHandler{CommandsChanged: routes.CommandsChanged, Locks: locks, CatalogLock: &catalogLock, InstanceLock: new(sync.Mutex), ToolPolicies: editor, Projection: registry, ProfilesEditor: &edit.Editor{Projection: registry, Config: config, Store: store, Tools: catalog, Router: routes, Locks: locks}}).Register(mux)
	return authentication.Require(mux)
}
