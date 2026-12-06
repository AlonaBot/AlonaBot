package broker

import (
	"context"
	"log/slog"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
)

// agentID 解析当前配置的 Agent 插件标识，未配置或解析失败时返回安全错误。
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

// callable 按 [router.ServiceAccessible] 判断访问；未配置 Agent 解析时 allowlist 中的别名不授权任何插件。
func (b *Broker) callable(ctx context.Context, spec *pb.ServiceSpec, caller, target string) (bool, *pb.ErrorInfo) {
	agent := b.agent
	if agent == nil {
		agent = func(context.Context) (string, error) { return "", nil }
	}
	allowed, err := router.ServiceAccessible(ctx, spec, caller, target, agent)
	if err != nil {
		slog.ErrorContext(ctx, "resolve agent failed", "error", err)
		return false, &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_INTERNAL, SafeMessage: "resolve agent failed"}
	}
	return allowed, nil
}
