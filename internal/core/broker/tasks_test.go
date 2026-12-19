package broker

import (
	"context"
	"testing"

	"github.com/AlonaBot/AlonaBot/contracts/execution"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/wire"
)

// TestTaskManagementDenied 验证所有插件转发入口在解析别名后、查找或唤醒 Agent 前拒绝管理调用。
func TestTaskManagementDenied(t *testing.T) {
	b := New(Options{Router: router.New(router.Options{}), Agent: func(context.Context) (string, error) { return execution.OfficialAgentID, nil }})
	caller := router.NewCaller("third-party", "v1")
	agent := router.NewCaller(execution.OfficialAgentID, "v1")
	for _, provider := range []string{execution.OfficialAgentID, router.AgentAlias} {
		for _, service := range []string{execution.LiveTasksService, execution.CancelTaskService} {
			in := &wire.Inbound{Target: provider + "/" + service}
			for path, response := range map[string]wire.Response{
				"call":   b.Call(t.Context(), caller, in).Response,
				"fixed":  b.CallSession(t.Context(), caller, agent, in),
				"stream": b.forward(t.Context(), caller, in, nil, &serviceStream{}).Response,
			} {
				if response.Err.GetCode() != pb.ErrorCode_ERROR_CODE_PERMISSION_DENIED {
					t.Fatalf("%s %s: %v", path, in.Target, response.Err)
				}
			}
		}
	}
}
