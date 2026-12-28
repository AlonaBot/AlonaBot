package app

import (
	"context"
	"errors"
	"time"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/shared/clock"
	"github.com/AlonaBot/AlonaBot/internal/shared/inproc"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
	"google.golang.org/protobuf/proto"
)

// dispatchObserver 将分发结果交给本次同进程套件；没有观察者时返回 nil。
func (a *assembly) dispatchObserver() func(router.Dispatch) {
	if harness := a.harness; harness != nil && harness.Dispatched != nil {
		return func(d router.Dispatch) {
			result := inproc.Dispatch{Started: d.Started, TraceIDs: d.TraceIDs, InstanceID: d.InstanceID, SourceEventID: d.SourceEventID, Waiting: d.Waiting}
			for _, outcome := range d.Outcomes {
				result.Outcomes = append(result.Outcomes, inproc.Outcome{TraceID: outcome.TraceID, PluginID: outcome.PluginID, RouteID: outcome.RouteID, ErrorCode: int32(outcome.Err.GetCode()), SafeMessage: outcome.Err.GetSafeMessage(), Waiting: outcome.Waiting})
			}
			for _, diagnostic := range d.Diagnostics {
				result.Diagnostics = append(result.Diagnostics, inproc.Diagnostic{Phase: string(diagnostic.Phase), TraceID: diagnostic.TraceID, PluginID: diagnostic.PluginID, RouteID: diagnostic.RouteID, ErrorCode: int32(diagnostic.Err.GetCode()), SafeMessage: diagnostic.Err.GetSafeMessage()})
			}
			harness.Dispatched(result)
		}
	}
	return nil
}

// bindHarnessScheduler 将手动触发入口交给同进程套件，并把调度回包转换成分发结果。
func (a *assembly) bindHarnessScheduler(harness *inproc.Harness) {
	completed := func(pluginID, routeID string, notify func(inproc.Dispatch)) func(string, wire.Response, error) {
		return func(runID string, response wire.Response, err error) {
			failure := response.Err
			if err != nil {
				var callError *wire.CallError
				if errors.As(err, &callError) {
					failure = callError.ErrorInfo
				} else {
					failure = &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_INTERNAL, SafeMessage: err.Error()}
				}
			} else if failure == nil {
				outcome := &pb.HandlerOutcome{}
				if response.Payload.Encoding != pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF || response.Payload.SchemaID != validate.SchemaID(outcome) || response.Payload.SchemaVersion != 1 {
					failure = &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_INTERNAL, SafeMessage: "invalid scheduled HandlerOutcome schema"}
				} else if err := proto.Unmarshal(response.Payload.Bytes, outcome); err != nil {
					failure = &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_INTERNAL, SafeMessage: err.Error()}
				}
			}
			notify(inproc.Dispatch{RunID: runID, Outcomes: []inproc.Outcome{{PluginID: pluginID, RouteID: routeID, ErrorCode: int32(failure.GetCode()), SafeMessage: failure.GetSafeMessage()}}})
		}
	}
	harness.Trigger = func(ctx context.Context, pluginID, jobID string, notify func(inproc.Dispatch)) error {
		return a.scheduler.Trigger(ctx, pluginID, jobID, completed(pluginID, "job."+jobID, notify))
	}
	harness.TriggerTask = func(ctx context.Context, pluginID, taskName, key string, notify func(inproc.Dispatch)) error {
		return a.scheduler.TriggerTask(ctx, pluginID, taskName, key, completed(pluginID, "task."+taskName, notify))
	}
}

type harnessClock struct{ h *inproc.Harness }

// Now 读取同进程测试套件的当前时间。
func (c harnessClock) Now() time.Time { return c.h.Now() }

// AfterFunc 沿同一套件时钟登记到期回调。
func (c harnessClock) AfterFunc(d time.Duration, f func()) clock.Timer { return c.h.AfterFunc(d, f) }

// NewTimer 沿同一套件时钟登记到期通知。
func (c harnessClock) NewTimer(d time.Duration) clock.Timer { return c.h.NewTimer(d) }
