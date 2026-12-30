package tool

import (
	"context"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/core/tracing"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
)

type confirmationResult struct {
	decided bool
	safe    *pb.ErrorInfo
}

// confirmation 记录确认流程的预检、提示、等待及终态。
func (i *invoker) confirmation(ctx context.Context, caller router.Caller, parent *router.Invocation, name, detail string, arguments bool, model string) (bool, *pb.ErrorInfo) {
	step := tracing.Step{Category: tracing.Wait, Operation: tracing.ToolConfirmation, Source: caller.PluginID, Target: tracing.Target(parent.DefaultTarget)}
	result := tracing.Record(ctx, step, func(ctx context.Context) confirmationResult {
		decided, safe := i.ask(ctx, caller, parent, name, detail, arguments, model)
		return confirmationResult{decided: decided, safe: safe}
	}, func(result confirmationResult) tracing.Outcome {
		return tracing.Result(wire.Response{Err: result.safe}, nil)
	})
	return result.decided, result.safe
}

// waitDecision 报告提示已发出，并等到首次有效点击或调用期限结束。
func waitDecision(ctx context.Context, decision <-chan bool) (bool, error) {
	tracing.From(ctx).Phase("waiting", "")
	select {
	case allowed := <-decision:
		return allowed, nil
	case <-ctx.Done():
		return false, ctx.Err()
	}
}
