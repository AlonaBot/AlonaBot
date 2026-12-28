package broker

import (
	"context"
	"log/slog"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/permission"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
)

// callable 按完整调用路径判断服务可见性或调用权限。
func (b *Broker) callable(ctx context.Context, route *pb.RouteDescriptor, caller, target string, in *wire.Inbound) (bool, *pb.ErrorInfo) {
	input := permission.Input{Caller: caller, Provider: target, Agent: b.agent, Discover: in == nil}
	if in != nil {
		if parent, ok := router.ParentInvocation(in); ok {
			input.Granted = parent.Event.GetActor().GetPermissions()
		}
	}
	result, err := input.Evaluate(ctx, route.GetPermission())
	if err != nil {
		slog.Error("resolve agent failed", "error", err)
		return false, &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_INTERNAL, SafeMessage: "resolve agent failed"}
	}
	return result == permission.Allowed, nil
}
