package message

import (
	"context"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/wire"
)

// SetAdapterActionPolicy 在服务发布前绑定 policy 与 authorize，分别决定发现可见性和执行策略。
// 两者都拿到已准入 target 与可信父调用；policy 返回 nil 映射表示调用者不适用 Agent 工具策略。
// authorize 返回安全错误时终止执行；返回 nil 不免除调用方的会话准入或代次复核。
func (s *Service) SetAdapterActionPolicy(
	policy func(context.Context, router.Caller, *wire.Inbound, *pb.Target, []*pb.ActionDeclaration) (map[*pb.ActionDeclaration]pb.ToolPolicy, *pb.ErrorInfo),
	authorize func(context.Context, router.Caller, *wire.Inbound, *pb.Target, string, uint32, string) *pb.ErrorInfo,
) {
	s.adapterActionPolicies, s.authorizeAdapterAction = policy, authorize
}
