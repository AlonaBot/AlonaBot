package manage_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/adminauth"
	"github.com/AlonaBot/AlonaBot/internal/core/buttons"
	"github.com/AlonaBot/AlonaBot/internal/core/host"
	"github.com/AlonaBot/AlonaBot/internal/core/manage"
	coreprofile "github.com/AlonaBot/AlonaBot/internal/core/profile"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/core/state/profile"
	"github.com/AlonaBot/AlonaBot/internal/core/tool"
	"github.com/AlonaBot/AlonaBot/internal/wire"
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
	token, err := adminauth.InitToken(t.Context(), store.Admin, dir)
	if err != nil {
		t.Fatal(err)
	}
	routes := router.New(router.Options{})
	catalog := tool.New(store, routes, coreprofile.Reader{Store: store}, nil)
	auth := adminauth.New(store.Admin, time.Now, &url.URL{Scheme: "http", Host: "localhost"}, dir)
	handler := manage.New(manage.Options{Store: store, Router: routes, Tools: catalog, Components: offlineComponents{}}).Handler(auth)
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
	const path = "/api/v2/tools/policies"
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
	const defaultPath = "/api/v2/profiles/default/tools"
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
	const profilePath = "/api/v2/profiles/other/tools"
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
