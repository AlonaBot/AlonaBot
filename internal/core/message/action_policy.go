package message

import (
	"context"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
)

// SetAdapterActionPolicy 在服务开始接收请求前设置两个回调。
// 查目录时调用 policy。它返回 nil 映射时，表示不按 Agent 策略筛选。
// 执行动作前调用 authorize。它返回错误就停止；成功后仍须重查会话权限和实例是否被替换。
// 两个回调收到的都是 Core 已检查过的 target 与原始调用信息。
func (s *Service) SetAdapterActionPolicy(
	policy func(context.Context, router.Caller, *wire.Inbound, *pb.Target, []*pb.ActionDeclaration) (map[*pb.ActionDeclaration]pb.ToolPolicy, *pb.ErrorInfo),
	authorize func(context.Context, router.Caller, *wire.Inbound, *pb.Target, *pb.ActionDeclaration, string, string) *pb.ErrorInfo,
) {
	s.adapterActionPolicies, s.authorizeAdapterAction = policy, authorize
}
