package broker

import (
	"context"
	"testing"
	"time"

	"github.com/AlonaBot/AlonaBot/contracts/execution"
	"github.com/AlonaBot/AlonaBot/contracts/i18n"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
)

type fakeAgentPlugin struct {
	id     string
	routes []*pb.RouteDescriptor
	call   func(context.Context, wire.Request) (wire.Response, error)
}

func (f fakeAgentPlugin) PluginID() string              { return f.id }
func (f fakeAgentPlugin) Activated() bool               { return true }
func (f fakeAgentPlugin) Routes() []*pb.RouteDescriptor { return f.routes }
func (f fakeAgentPlugin) Messages() *i18n.Catalog       { return nil }
func (f fakeAgentPlugin) DefaultLocale() string         { return "" }
func (f fakeAgentPlugin) Call(ctx context.Context, req wire.Request) (wire.Response, error) {
	return f.call(ctx, req)
}
func (f fakeAgentPlugin) SendEvent(context.Context, string, *pb.BusEvent) error { return nil }

// TestTaskManagementFollowsRoutePermission 验证 Broker 不再硬编码拦截任务管理服务，而是按目标组件自身的路由权限声明判定访问。
func TestTaskManagementFollowsRoutePermission(t *testing.T) {
	const customAgentID = "community-agent"
	routes := router.New(router.Options{})
	agentCaller := router.NewCaller(customAgentID, "v1")
	routes.Attach(fakeAgentPlugin{
		id: customAgentID,
		routes: []*pb.RouteDescriptor{
			{
				RouteId: "svc." + execution.LiveTasksService,
				Kind:    pb.RouteKind_ROUTE_KIND_SERVICE,
				Permission: &pb.Permission{
					Node: &pb.Permission_Caller{Caller: &pb.CallerPermission{Match: &pb.CallerPermission_Any{Any: true}}},
				},
				Spec: &pb.RouteDescriptor_Service{Service: &pb.ServiceSpec{
					ServiceName: execution.LiveTasksService,
					Encoding:    pb.PayloadEncoding_PAYLOAD_ENCODING_JSON,
				}},
			},
			{
				RouteId: "svc." + execution.CancelTaskService,
				Kind:    pb.RouteKind_ROUTE_KIND_SERVICE,
				Permission: &pb.Permission{
					Node: &pb.Permission_Caller{Caller: &pb.CallerPermission{Match: &pb.CallerPermission_Self{Self: true}}},
				},
				Spec: &pb.RouteDescriptor_Service{Service: &pb.ServiceSpec{
					ServiceName: execution.CancelTaskService,
					Encoding:    pb.PayloadEncoding_PAYLOAD_ENCODING_JSON,
					Reentrant:   true,
				}},
			},
		},
		call: func(_ context.Context, _ wire.Request) (wire.Response, error) {
			return wire.Response{Payload: wire.Payload{Encoding: pb.PayloadEncoding_PAYLOAD_ENCODING_JSON, Bytes: []byte(`{"tasks":[]}`)}}, nil
		},
	}, agentCaller)

	b := New(Options{
		Router:         routes,
		Agent:          func(context.Context) (string, error) { return customAgentID, nil },
		MaxDepth:       4,
		RequestTimeout: 5 * time.Second,
	})
	caller := router.NewCaller("third-party", "v1")
	routes.Attach(fakeAgentPlugin{id: "third-party"}, caller)

	jsonReq := wire.Payload{Encoding: pb.PayloadEncoding_PAYLOAD_ENCODING_JSON, Bytes: []byte(`{}`)}

	// 1. 允许任意调用方的 agent.tasks.list 可经组件 ID 与 @agent 别名正常调用。
	for _, target := range []string{customAgentID + "/" + execution.LiveTasksService, router.AgentAlias + "/" + execution.LiveTasksService} {
		resp := b.Call(t.Context(), caller, &wire.Inbound{Target: target, Payload: jsonReq}).Response
		if resp.Err != nil {
			t.Fatalf("call %s: unexpected err %v", target, resp.Err)
		}
	}

	// 2. 仅允许 Self 的 agent.tasks.cancel 由路由自身权限拒绝第三方插件，允许 Agent 自身调用。
	denied := b.Call(t.Context(), caller, &wire.Inbound{Target: router.AgentAlias + "/" + execution.CancelTaskService, Payload: jsonReq}).Response
	if denied.Err.GetCode() != pb.ErrorCode_ERROR_CODE_PERMISSION_DENIED {
		t.Fatalf("cancel by third-party: got %v, want PERMISSION_DENIED", denied.Err)
	}
	selfResp := b.Call(t.Context(), agentCaller, &wire.Inbound{Target: customAgentID + "/" + execution.CancelTaskService, Payload: jsonReq}).Response
	if selfResp.Err != nil {
		t.Fatalf("cancel by self: unexpected err %v", selfResp.Err)
	}
}
