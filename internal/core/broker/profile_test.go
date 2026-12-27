package broker

import (
	"context"
	"testing"
	"time"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/profile"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/wire"
)

// TestAgentProfileAccess 验证 Agent 的两种服务寻址都遵守当前会话的开关，无会话的管理调用不受影响。
func TestAgentProfileAccess(t *testing.T) {
	// 1. 安装一个按调用权限向所有插件开放服务的 Agent。
	ctx := t.Context()
	store, err := state.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	const id = "community-agent"
	if err := store.Component.AddInstall(ctx, component.Install{PluginID: id, Role: component.RoleAgent, BuildDigest: []byte{}}); err != nil {
		t.Fatal(err)
	}
	routes := router.New(router.Options{Agent: store.Component.AgentID, Profiles: profile.Reader{Store: store}})
	payload := wire.Payload{Encoding: pb.PayloadEncoding_PAYLOAD_ENCODING_JSON, Bytes: []byte(`{}`)}
	routes.Attach(fakeAgentPlugin{id: id, routes: []*pb.RouteDescriptor{{
		RouteId: "svc.chat", Kind: pb.RouteKind_ROUTE_KIND_SERVICE,
		Permission: &pb.Permission{Node: &pb.Permission_Caller{Caller: &pb.CallerPermission{Match: &pb.CallerPermission_Any{Any: true}}}},
		Spec:       &pb.RouteDescriptor_Service{Service: &pb.ServiceSpec{ServiceName: "chat", Encoding: payload.Encoding}},
	}}, call: func(context.Context, wire.Request) (wire.Response, error) {
		return wire.Response{Payload: payload}, nil
	}}, router.NewCaller(id, "v1"))
	caller := router.NewCaller("other", "v1")
	routes.Attach(fakeAgentPlugin{id: caller.PluginID}, caller)
	b := New(Options{Router: routes, Agent: store.Component.AgentID, MaxDepth: 4, RequestTimeout: time.Second})

	// 2. 缺省启用，停用后只拒绝带会话的请求，重新启用后可再次访问。
	check := func(session *pb.Target, want pb.ErrorCode) {
		t.Helper()
		for _, name := range []string{id, router.AgentAlias} {
			in := &wire.Inbound{Target: name + "/chat", Payload: payload}
			if session != nil {
				in.ParentCallID = 1
				in.ParentAttach = &router.Invocation{PluginID: caller.PluginID, DefaultTarget: session, ProfileID: profile.Default, Depth: 1}
			}
			if result := b.Call(ctx, caller, in).Response; result.Err.GetCode() != want {
				t.Fatalf("%s: got %v, want %s", name, result.Err, want)
			}
		}
	}
	target := &pb.Target{AdapterInstanceId: "test", ChatId: "group:work"}
	check(target, pb.ErrorCode_ERROR_CODE_UNSPECIFIED)
	setEnabled := func(enabled bool) {
		t.Helper()
		if err := store.Profile.PatchPlugin(ctx, profile.Default, id, &enabled, nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	setEnabled(false)
	check(target, pb.ErrorCode_ERROR_CODE_PERMISSION_DENIED)
	check(nil, pb.ErrorCode_ERROR_CODE_UNSPECIFIED)
	setEnabled(true)
	check(target, pb.ErrorCode_ERROR_CODE_UNSPECIFIED)
}
