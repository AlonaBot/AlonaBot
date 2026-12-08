package router

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/tracing"
	"github.com/AlonaBot/AlonaBot/internal/wire"
)

type dispatchResult struct {
	handlerCallResult
	decoded     *pb.HandlerOutcome
	decodeError error
}

// stopped 检查实际解码的结果是否要求停止传播。
func (r dispatchResult) stopped() bool {
	return r.decoded.GetPropagation() == pb.Propagation_PROPAGATION_STOP
}

// eventOutcome 保留首次调用错误，仅在调用成功时采用后续解码错误。
func (r dispatchResult) eventOutcome() tracing.Outcome {
	out := r.traceResult()
	if r.decodeError != nil && out.Status == tracing.Succeeded {
		return tracing.Result(wire.Response{}, r.decodeError)
	}
	return out
}

// commandOutcome 以实际参数绑定和 Rule 结果区分命令的失败与未匹配阶段。
func (r dispatchResult) commandOutcome() tracing.Outcome {
	out := r.eventOutcome()
	if errors.Is(r.err, errCommandArguments) {
		out.Code = pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT
	}
	if r.decoded != nil && !r.decoded.GetMatched() {
		out.Phase = "rule_unmatched"
	}
	return out
}

// recordFilterFailure 保留筛选错误；成功或普通不匹配均没有独立步骤。
func recordFilterFailure(ctx context.Context, c candidate, ev *pb.Event, err error) {
	step := routeStep(tracing.Event, "event.filter", c, ev)
	_ = tracing.Record(tracing.RootContext(ctx), step, func(ctx context.Context) error {
		routeID := c.route.GetRouteId()
		slog.WarnContext(ctx, fmt.Sprintf("Failed to read the message filter for route %s of component %s: %v", routeID, c.pluginID, err), "plugin_id", c.pluginID, "route_id", routeID, "event_id", ev.GetEventId(), "error", err)
		return err
	}, func(err error) tracing.Outcome { return tracing.Result(wire.Response{}, err) })
}
