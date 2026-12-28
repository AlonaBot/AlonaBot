package router

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/AlonaBot/AlonaBot/contracts/debugapi"
	"github.com/AlonaBot/AlonaBot/contracts/message"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/shared/adminapi"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

type debugObservation struct {
	traces  map[string]bool
	replies []adminapi.EventReply
	done    chan Dispatch
}

// DebugEvent 注入标准 Adapter 事件，沿用真实实例的入站验证和路由；取消仅结束本次观察。
func (r *Router) DebugEvent(ctx context.Context, event *pb.Event) (adminapi.EventResult, error) {
	// 1. 固定注入所用的真实 Adapter 实例，确认实例提供调试注入入口。
	ctx, instance, ok := r.adapters.Pin(ctx, event.GetAdapterInstanceId())
	if !ok {
		return adminapi.EventResult{}, fmt.Errorf("adapter instance is unavailable")
	}
	injector, ok := instance.(interface {
		Inject(context.Context, *pb.Event) error
	})
	if !ok {
		return adminapi.EventResult{}, fmt.Errorf("adapter instance does not support event injection")
	}

	// 2. 按源事件 ID 提前登记观测，避免漏掉注入后立即产生的回执。
	source := event.GetSourceEventId()
	observation := &debugObservation{traces: map[string]bool{}, done: make(chan Dispatch, 1)}
	r.mu.Lock()
	if r.debugEvents == nil {
		r.debugEvents = map[string]*debugObservation{}
	}
	if _, exists := r.debugEvents[source]; exists {
		r.mu.Unlock()
		return adminapi.EventResult{}, fmt.Errorf("source event is already being observed")
	}
	r.debugEvents[source] = observation
	r.mu.Unlock()
	defer func() { r.mu.Lock(); delete(r.debugEvents, source); r.mu.Unlock() }()

	// 3. 注入后等待实际分发，返回执行结果、诊断和已收到的回复。
	if err := injector.Inject(ctx, event); err != nil {
		return adminapi.EventResult{}, err
	}

	select {
	case d := <-observation.done:
		result := adminapi.EventResult{EventResult: debugapi.EventResult{TraceIDs: d.TraceIDs, Waiting: d.Waiting}}
		r.mu.Lock()
		result.Replies = append([]adminapi.EventReply(nil), observation.replies...)
		r.mu.Unlock()
		for _, o := range d.Outcomes {
			result.Outcomes = append(result.Outcomes, debugapi.Outcome{TraceID: o.TraceID, PluginID: o.PluginID, RouteID: o.RouteID, Waiting: o.Waiting, Error: debugError(o.Err)})
		}
		for _, diagnostic := range d.Diagnostics {
			result.Diagnostics = append(result.Diagnostics, debugapi.Diagnostic{Phase: diagnostic.Phase, TraceID: diagnostic.TraceID, PluginID: diagnostic.PluginID, RouteID: diagnostic.RouteID, Error: debugError(diagnostic.Err)})
		}
		return result, nil
	case <-ctx.Done():
		return adminapi.EventResult{}, ctx.Err()
	case <-r.ctx.Done():
		return adminapi.EventResult{}, r.ctx.Err()
	}
}

// debugError 将协议错误转换为调试错误；无错误时返回 nil。
func debugError(err *pb.ErrorInfo) *debugapi.Error {
	if err == nil {
		return nil
	}
	raw, _ := protojson.Marshal(err)
	return &debugapi.Error{Code: strings.TrimPrefix(err.Code.String(), "ERROR_CODE_"), Message: err.SafeMessage, Details: raw}
}

// publishDispatch 更新调试观察者的跟踪 ID，并向相应观察者发布分发结果。
func (r *Router) publishDispatch(d Dispatch) {
	r.mu.Lock()
	if observer := r.debugEvents[d.SourceEventID]; observer != nil {
		for _, trace := range d.TraceIDs {
			observer.traces[trace] = true
		}
		if !d.Started {
			observer.done <- d
		}
	}
	r.mu.Unlock()
	if r.dispatched != nil {
		r.dispatched(d)
	}
}

// ObserveReply 记录出站消息摘要，并将真实平台回执和错误归属正在观察的事件 trace。
func (r *Router) ObserveReply(ctx context.Context, pluginID string, invocation *Invocation, operation string, target *pb.Target, chain *pb.MessageChain, receipt *pb.SendResult, safe *pb.ErrorInfo, duration time.Duration) {
	routeID := ""
	if invocation != nil {
		routeID = invocation.RouteID
	}
	r.logReply(pluginID, routeID, operation, target, chain, receipt, safe, duration)
	id := wire.TraceID(ctx)
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, observer := range r.debugEvents {
		if !observer.traces[id] {
			continue
		}
		content, _ := protojson.Marshal(chain)
		var result []byte
		if receipt != nil {
			result, _ = protojson.Marshal(proto.CloneOf(receipt))
		}
		observer.replies = append(observer.replies, adminapi.EventReply{
			Reply: debugapi.Reply{
				TraceID: id, Operation: operation, Session: message.SessionFromProto(target),
				Chain: content, Result: result, Error: debugError(safe),
			},
			AdapterID: target.GetAdapterId(), AccountID: target.GetAccountId(),
		})
	}
}
