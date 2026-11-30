package broker

import (
	"context"
	"log/slog"
	"slices"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
)

func (b *Broker) agentID(ctx context.Context) (string, *pb.ErrorInfo) {
	if b.agent == nil {
		return "", &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_UNAVAILABLE, SafeMessage: "agent is not available"}
	}
	id, err := b.agent(ctx)
	if err != nil {
		slog.ErrorContext(ctx, "resolve agent failed", "error", err)
		return "", &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_INTERNAL, SafeMessage: "resolve agent failed"}
	}
	if id == "" {
		return "", &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_UNAVAILABLE, SafeMessage: "agent is not available"}
	}
	return id, nil
}

func (b *Broker) callable(ctx context.Context, spec *pb.ServiceSpec, caller, target string) (bool, *pb.ErrorInfo) {
	if router.ServiceCallable(spec, caller, target, "") {
		return true, nil
	}
	if spec.GetAccess() != pb.ServiceAccess_SERVICE_ACCESS_ALLOWLIST || !slices.Contains(spec.GetAllowlistPluginIds(), "@agent") {
		return false, nil
	}
	id, err := b.agentID(ctx)
	if err != nil {
		if err.GetCode() == pb.ErrorCode_ERROR_CODE_UNAVAILABLE {
			return false, nil
		}
		return false, err
	}
	return router.ServiceCallable(spec, caller, target, id), nil
}
