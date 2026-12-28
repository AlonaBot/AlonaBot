package router

import (
	"context"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/tracing"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
)

type recordedPlugin struct{ Plugin }

type handlerCallResult struct {
	response wire.Response
	err      error
}

// traceResult 从 Wire 的响应和实际传输结果取得 Handler 终态。
func (r handlerCallResult) traceResult() tracing.Outcome {
	return tracing.Result(r.response, r.err)
}

// Call 为命令、事件和定时 Handler 建立独立步骤。其余 RPC 沿用发起入口的步骤。
func (p *recordedPlugin) Call(ctx context.Context, request wire.Request) (wire.Response, error) {
	inv, ok := request.Attach.(*Invocation)
	if !ok || inv.Continuation || request.Payload.SchemaID != validate.SchemaID(&pb.HandlerRequest{}) {
		return p.Plugin.Call(ctx, request)
	}

	step := tracing.Step{Category: tracing.Event, Operation: "handler.run", Name: request.Target, Source: p.PluginID()}
	if inv.Event.GetSourceKind() != pb.EventSourceKind_EVENT_SOURCE_KIND_SCHEDULER {
		step.EventID, step.EventType = inv.Event.GetEventId(), inv.Event.GetEventType()
		step.Target = tracing.Target(inv.DefaultTarget)
		if inv.candidate.route.GetKind() == pb.RouteKind_ROUTE_KIND_COMMAND {
			step.Category = tracing.Command
		}
	}
	result := tracing.Record(ctx, step, func(ctx context.Context) handlerCallResult {
		response, err := p.Plugin.Call(ctx, request)
		return handlerCallResult{response: response, err: err}
	}, handlerCallResult.traceResult)
	return result.response, result.err
}
