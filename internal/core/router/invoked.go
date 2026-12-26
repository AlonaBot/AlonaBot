package router

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/AlonaBot/AlonaBot/contracts/debugapi"
	contractmessage "github.com/AlonaBot/AlonaBot/contracts/message"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/adapter"
	corei18n "github.com/AlonaBot/AlonaBot/internal/core/i18n"
	"github.com/AlonaBot/AlonaBot/internal/core/profile"
	"github.com/AlonaBot/AlonaBot/internal/core/tracing"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"google.golang.org/protobuf/proto"
)

const (
	commandInvokedEvent = "command.invoked"
	commandDeniedKey    = "core.command.denied"
	commandDisabledKey  = "core.command.disabled"
)

// commandAllowed 核对路由可用性与当前命令策略，记录策略拒绝的分发结果。deniedCommand 非空时才回复显式路径命令。
func (r *Router) commandAllowed(ctx context.Context, c *candidate, ev *pb.Event, state *dispatchState, deniedCommand string) bool {
	if ctx.Err() != nil || !r.available(*c) {
		return false
	}
	if failure := r.commandPolicyFailure(profile.WithView(ctx), c, ev); failure != nil {
		r.recordRouteRejection(ctx, state, *c, ev, tracing.Command, failure)
		result := commandPolicyResult(failure.GetCode())
		r.commandInvoked(*c, ev, result, 0, adapter.EventDefinitions(ctx))
		if deniedCommand != "" && result == contractmessage.CommandDenied {
			key := commandDeniedKey
			if failure.GetCode() == pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION {
				key = commandDisabledKey
			}
			text, err := corei18n.Messages().Format([]string{ev.GetActor().GetLocale(), c.defaultLocale()}, key, map[string]string{"command": deniedCommand})
			if err != nil {
				slog.Warn(fmt.Sprintf("Failed to format the rejection for command %s of component %s: %v", c.route.GetRouteId(), c.pluginID, err), "plugin_id", c.pluginID, "route_id", c.route.GetRouteId(), "error", err)
			} else {
				r.sendReply(ctx, *c, ev, &pb.MessageChain{Segments: []*pb.Segment{{Data: &pb.Segment_Text{Text: &pb.TextSegment{Text: text}}}}}, nil)
			}
		}
		return false
	}
	return true
}

// commandPolicyResult 将策略禁止和命令停用映射为拒绝，其余失败映射为执行错误。
func commandPolicyResult(code pb.ErrorCode) contractmessage.CommandResult {
	// FAILED_PRECONDITION 表示命令已被策略停用。
	if code == pb.ErrorCode_ERROR_CODE_PERMISSION_DENIED || code == pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION {
		return contractmessage.CommandDenied
	}
	return contractmessage.CommandError
}

// commandInvoked 只保留调用身份、结果及原 Target/Actor，沿有界事件队列交付。Raw 接收每条消息，不算命令调用，不产生事件。
func (r *Router) commandInvoked(c candidate, original *pb.Event, result contractmessage.CommandResult, duration time.Duration, definitions *adapter.Definitions) {
	if c.route.GetCommand().GetMatch() == pb.CommandMatch_COMMAND_MATCH_RAW {
		return
	}
	name := c.route.GetRouteId()
	if c.route.GetCommand().GetMatch() == pb.CommandMatch_COMMAND_MATCH_PATH {
		names := c.names
		if names == nil {
			names = declaredCommandNames(c.route.GetCommand())
		}
		name = strings.Join(names[0], " ")
	}
	id := make([]byte, traceIDBytes)
	rand.Read(id)
	ev := &pb.Event{
		EventId: hex.EncodeToString(id), EventType: commandInvokedEvent, OccurredAtUnixMs: time.Now().UnixMilli(),
		SourceKind: original.GetSourceKind(), AdapterId: original.AdapterId,
		AdapterInstanceId: original.AdapterInstanceId, AccountId: original.AccountId,
		Target: proto.CloneOf(original.GetTarget()), Actor: proto.CloneOf(original.GetActor()), ChatType: original.GetChatType(),
		EventPayload: &pb.EventPayload{Kind: &pb.EventPayload_CommandInvoked{CommandInvoked: &pb.CommandInvokedPayload{
			PluginId: c.pluginID, RouteId: c.route.GetRouteId(), CommandName: name, Result: string(result), DurationMs: uint64(duration.Milliseconds()),
		}}},
	}
	// Deliver 不等待空闲分发槽，事件订阅者可以继续调用插件而不占住原命令链。
	if err := r.Deliver(adapter.WithDefinitions(r.ctx, definitions), ev); err != nil {
		slog.Warn(fmt.Sprintf("Failed to deliver the invocation event for command %s of component %s: %v", c.route.GetRouteId(), c.pluginID, err), "plugin_id", c.pluginID, "route_id", c.route.GetRouteId(), "error", err)
	}
}

// routeStep 使用登记的路由名和 Core 保留的事件身份生成步骤元数据。
func routeStep(category tracing.Category, operation string, c candidate, ev *pb.Event) tracing.Step {
	return tracing.Step{Root: true, Category: category, Operation: operation, Name: c.route.GetRouteId(), Source: c.pluginID,
		EventID: ev.GetEventId(), EventType: ev.GetEventType(), Target: tracing.Target(ev.GetTarget())}
}

// recordRouteRejection 共享派发诊断的追踪标识并记录策略终态。
func (r *Router) recordRouteRejection(ctx context.Context, state *dispatchState, c candidate, ev *pb.Event, category tracing.Category, failure *pb.ErrorInfo) {
	step := routeStep(category, "route.admission", c, ev)
	tracing.Record(tracing.RootContext(ctx), step, func(ctx context.Context) *pb.ErrorInfo {
		r.recordDiagnostic(ctx, state, c, debugapi.PhaseAdmission, failure)
		return failure
	}, func(failure *pb.ErrorInfo) tracing.Outcome {
		result := tracing.Result(wire.Response{Err: failure}, nil)
		if commandPolicyResult(failure.GetCode()) == contractmessage.CommandDenied {
			result.Status = tracing.Denied
		}
		return result
	})
}
