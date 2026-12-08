package hook

import (
	"context"
	"time"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/tracing"
	"github.com/AlonaBot/AlonaBot/internal/wire"
)

type hookResult struct {
	event *pb.Event
	stop  bool
	chain *pb.MessageChain
	safe  *pb.ErrorInfo
	err   error
}

var hookOperations = map[pb.HookPhase]string{
	pb.HookPhase_HOOK_PHASE_PRE_EVENT:   "hook.pre_event",
	pb.HookPhase_HOOK_PHASE_BEFORE_SEND: "hook.before_send",
	pb.HookPhase_HOOK_PHASE_AFTER_SEND:  "hook.after_send",
}

// execute 记录一次完整的 Hook 执行；入站 Hook 单独成根，出站 Hook 沿用发送步骤。
func (h *Runner) execute(ctx context.Context, candidate candidate, target *pb.Target, event *pb.Event, run func(context.Context, string) hookResult) hookResult {
	phase := candidate.route.GetHook().GetPhase()
	step := tracing.Step{Category: tracing.Hook, Operation: hookOperations[phase], Name: candidate.route.GetRouteId(), Source: candidate.caller.PluginID, Target: tracing.Target(target)}
	var profileID string
	if phase == pb.HookPhase_HOOK_PHASE_PRE_EVENT {
		step.StartedAt = time.Now()
		var enabled bool
		var err error
		profileID, enabled, err = h.router.Profile(ctx, candidate.caller.PluginID, target)
		if err == nil && !enabled {
			return hookResult{event: event}
		}
		if err != nil {
			run = func(ctx context.Context, _ string) hookResult {
				return hookResult{err: preEventFailure(ctx, candidate, err)}
			}
		}

		step.Root, step.EventID, step.EventType = true, event.GetEventId(), event.GetEventType()
		ctx = tracing.RootContext(ctx)
	}
	return tracing.Record(ctx, step, func(ctx context.Context) hookResult {
		return run(ctx, profileID)
	}, func(result hookResult) tracing.Outcome {
		return tracing.Result(wire.Response{Err: result.safe}, result.err)
	})
}
