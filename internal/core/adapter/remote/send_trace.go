package remote

import (
	"context"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/tracing"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
)

type platformReply struct {
	result *pb.SendResult
	safe   *pb.ErrorInfo
}

// observeSend 只为确认提示和结论建立独立的平台步骤；组件的消息服务已由 Mux 记录。
func observeSend(ctx context.Context, operation string, target *pb.Target, run func(context.Context) (*pb.SendResult, *pb.ErrorInfo)) (*pb.SendResult, *pb.ErrorInfo) {
	parent := tracing.CurrentStep(ctx)
	if parent.Operation != tracing.ToolConfirmation {
		return run(ctx)
	}

	step := tracing.Step{Category: tracing.Send, Operation: operation, Source: parent.Source, Target: tracing.Target(target)}
	result := tracing.Record(ctx, step, func(ctx context.Context) platformReply {
		receipt, safe := run(ctx)
		return platformReply{result: receipt, safe: safe}
	}, func(reply platformReply) tracing.Outcome {
		return tracing.Receipt(wire.Response{Err: reply.safe}, reply.result)
	})
	return result.result, result.safe
}
