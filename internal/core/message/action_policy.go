package message

import (
	"context"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/wire"
)

// SetAdapterActionPolicy 装配 Agent 动作的目录筛选与执行授权，在服务发布前调用。
func (s *Service) SetAdapterActionPolicy(
	policy func(context.Context, router.Caller, *wire.Inbound, *pb.Target, []*pb.ActionDeclaration) (map[*pb.ActionDeclaration]pb.ToolPolicy, *pb.ErrorInfo),
	authorize func(context.Context, router.Caller, *wire.Inbound, *pb.Target, string, uint32, string) *pb.ErrorInfo,
) {
	s.adapterActionPolicies, s.authorizeAdapterAction = policy, authorize
}
