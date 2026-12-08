// Package hook 执行已激活插件的三阶段 Hook，并将出站递归禁令保存在 Core 调用附件中。
//
// [Runner] 每次从 Router 读取候选，按 priority、plugin_id、route_id 顺序调用。
// BeforeSend 只接受 Chain 改写或错误；AfterSend 只观察回执，失败记录 WARN。
package hook

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/adapter"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/core/tracing"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"google.golang.org/protobuf/proto"
)

const schemaVersion = 1

// Runner 通过 Router 的当前插件绑定执行 Hook；各次执行独立收集候选。
// AfterSend 批次先占容量并固定 Session 引用，平台完成后交给独立观察 goroutine；
// Close 先关闭准入，再等全部预留与观察归还，排空超时才取消剩余观察。
type Runner struct {
	router   *router.Router
	opt      Options
	ctx      context.Context
	cancel   context.CancelFunc
	slots    chan struct{} // 容量覆盖平台发送前的预留、排队及正在观察的批次
	workers  chan struct{} // 只限制同时执行观察 Hook 的批次
	mu       sync.Mutex
	closed   bool // 由 mu 保护，与 pending.Add 一起串行关闭准入
	stopping chan struct{}
	drained  chan struct{}
	pending  sync.WaitGroup // 从预留成功计数，直到容量与 Session 引用归还
}

// Options 接入按接收 Session 准备事件和按 Adapter 声明复检改写的 Core 流程。
type Options struct {
	AfterSendConcurrency int                                 // 同时执行观察 Hook 的批次数，由装配层提供正值
	AfterSendCapacity    int                                 // 含发送前预留的批次总上限，由装配层提供正值
	RequestTimeout       time.Duration                       // 从平台完成起计算，包含等待观察执行槽的时间
	AcquireActivity      func(router.Caller) (func(), error) // 固定候选与发送方的活动引用；返回释放函数
	// Prepare 只替换媒体来源，保持链结构与遍历顺序；nil 时交付原业务副本。
	Prepare func(*pb.Event, router.Caller, *adapter.Definitions) (*pb.Event, error)
	Restore func(*pb.Event, router.Caller, *adapter.Definitions, map[string]*pb.IncomingMedia) error // 只按本次 Hook 的令牌快照恢复原来源。
}

// New 创建使用指定 Router 的 Hook 执行器。
func New(r *router.Router, opt Options) *Runner {
	ctx, cancel := context.WithCancel(context.Background())
	return &Runner{router: r, opt: opt, ctx: ctx, cancel: cancel, slots: make(chan struct{}, opt.AfterSendCapacity), workers: make(chan struct{}, opt.AfterSendConcurrency), stopping: make(chan struct{}), drained: make(chan struct{})}
}

type candidate struct {
	plugin router.Plugin
	caller router.Caller // 与候选插件的 Session 同时固定，替换后丢弃旧候选
	route  *pb.RouteDescriptor
}

// candidates 收集当前已激活 Session 中指定阶段的 Hook 并按执行优先级排序。
func (h *Runner) candidates(phase pb.HookPhase) []candidate {
	var candidates []candidate
	for _, plugin := range h.router.Plugins() {
		caller, ok := h.router.Caller(plugin.PluginID())
		if !ok {
			continue
		}
		plugin, ok = h.router.Plugin(caller.PluginID)
		if !ok || !plugin.Activated() {
			continue
		}
		for _, route := range plugin.Routes() {
			if route.GetKind() == pb.RouteKind_ROUTE_KIND_HOOK && route.GetHook().GetPhase() == phase {
				candidates = append(candidates, candidate{plugin: plugin, caller: caller, route: route})
			}
		}
	}
	slices.SortFunc(candidates, func(a, b candidate) int {
		if order := cmp.Compare(a.route.GetPriority(), b.route.GetPriority()); order != 0 {
			return order
		}
		if order := cmp.Compare(a.plugin.PluginID(), b.plugin.PluginID()); order != 0 {
			return order
		}
		return cmp.Compare(a.route.GetRouteId(), b.route.GetRouteId())
	})
	return candidates
}

// current 核对 Hook 候选仍绑定同一已激活的 Session。
func (h *Runner) current(candidate candidate) bool {
	caller, ok := h.router.Caller(candidate.caller.PluginID)
	return ok && caller == candidate.caller && candidate.plugin.Activated()
}

// PreEvent 顺序改写业务载荷；错误或 STOP 结束本次入站链，可信来源绑定始终沿用原事件。
func (h *Runner) PreEvent(ctx context.Context, ev *pb.Event) (*pb.EventPayload, bool, error) {
	current := proto.CloneOf(ev)
	definitions := adapter.EventDefinitions(ctx)
	for _, candidate := range h.candidates(pb.HookPhase_HOOK_PHASE_PRE_EVENT) {
		if !h.current(candidate) || !slices.Contains(candidate.route.GetHook().GetEventTypeFilter(), ev.GetEventType()) {
			continue
		}
		profileID, enabled, err := h.router.Profile(ctx, candidate.caller.PluginID, current.Target)
		if err == nil && !enabled {
			continue
		}
		var trace [16]byte
		rand.Read(trace[:])
		step := hookStep(candidate, "hook.pre_event", ev.GetTarget())
		step.EventID, step.EventType = ev.GetEventId(), ev.GetEventType()
		hookCtx, span := tracing.StartRoot(ctx, step, trace[:])
		if err != nil {
			span.End(tracing.Result(wire.Response{}, err))
			return current.EventPayload, false, preEventFailure(hookCtx, candidate, err)
		}
		stop, err := func() (stop bool, err error) {
			defer func() { span.End(tracing.Result(wire.Response{}, err)) }()
			prepared := proto.CloneOf(current)
			if h.opt.Prepare != nil {
				var err error
				prepared, err = h.opt.Prepare(prepared, candidate.caller, definitions)
				if err != nil {
					return false, preEventFailure(hookCtx, candidate, err)
				}
			}
			var originals map[string]*pb.IncomingMedia
			if h.opt.Restore != nil {
				originals, err = incomingSnapshots(current, prepared, definitions)
				if err != nil {
					return false, preEventFailure(hookCtx, candidate, err)
				}
			}

			parent := &router.Invocation{Definitions: definitions, ProfileID: profileID, Event: current, DefaultTarget: current.Target, Depth: 0}
			request := &pb.PreEventRequest{RouteId: candidate.route.GetRouteId(), Context: invocationContext(parent, false), Event: prepared}
			result := &pb.PreEventResult{}
			safe := call(hookCtx, candidate, request, result, parent, false)
			if safe == nil && result.EventPayload != nil {
				if !businessPayloadMatches(ev.GetEventType(), result.EventPayload) {
					safe = failure(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "pre-event payload does not match event type "+ev.GetEventType())
				} else {
					rewritten := proto.CloneOf(current)
					rewritten.EventPayload = result.EventPayload
					if h.opt.Restore != nil {
						// 只恢复 Hook 回传的业务载荷；关联 Message 仍保存 Core 对象 ID。
						returned := &pb.Event{EventId: rewritten.EventId, EventType: rewritten.EventType, Target: rewritten.Target, EventPayload: rewritten.EventPayload}
						if err := h.opt.Restore(returned, candidate.caller, definitions, originals); err != nil {
							return false, preEventFailure(hookCtx, candidate, err)
						}
					}

					// 消息 ID 属于来源绑定；每个后继 Hook 都读取原来的 ID。
					switch ev.GetEventType() {
					case "message.created":
						rewritten.EventPayload.GetMessageCreated().PlatformMessageId = ev.EventPayload.GetMessageCreated().GetPlatformMessageId()
					case "message.edited":
						rewritten.EventPayload.GetMessageEdited().PlatformMessageId = ev.EventPayload.GetMessageEdited().GetPlatformMessageId()
					case "reaction.added":
						rewritten.EventPayload.GetReactionAdded().PlatformMessageId = ev.EventPayload.GetReactionAdded().GetPlatformMessageId()
					}
					payload := rewritten.GetEventPayload()
					for _, chain := range []*pb.MessageChain{payload.GetMessageCreated().GetChain(), payload.GetMessageEdited().GetChain(), payload.GetMessageEdited().GetOldChain()} {
						if chain == nil {
							continue
						}
						if err := validate.IncomingChain(chain); err != nil {
							return false, preEventFailure(hookCtx, candidate, err)
						}
						if err := validate.IncomingSnapshots(chain, rewritten.Target); err != nil {
							return false, preEventFailure(hookCtx, candidate, err)
						}
					}
					if err := definitions.ValidateIncoming(rewritten); err != nil {
						return false, preEventFailure(hookCtx, candidate, err)
					}

					current = rewritten
				}
			}
			if safe != nil {
				return false, preEventFailure(hookCtx, candidate, &wire.CallError{ErrorInfo: safe})
			}
			if result.Propagation == pb.Propagation_PROPAGATION_STOP {
				return true, nil
			}
			return false, nil
		}()
		if stop || err != nil {
			return current.EventPayload, stop, err
		}

	}
	return current.EventPayload, false, nil
}

// preEventFailure 记录入站 Hook 失败，并返回保留原原因的路由错误。
func preEventFailure(ctx context.Context, candidate candidate, err error) error {
	slog.WarnContext(ctx, fmt.Sprintf("Pre-event hook %s of component %s failed: %v", candidate.route.GetRouteId(), candidate.caller.PluginID, err), "plugin_id", candidate.caller.PluginID, "route_id", candidate.route.GetRouteId(), "error", err)
	return fmt.Errorf("pre-event hook %s/%s: %w", candidate.caller.PluginID, candidate.route.GetRouteId(), err)
}

// businessPayloadMatches 核对可改写业务事件的类型与 Protobuf 载荷分支相符。
func businessPayloadMatches(eventType string, payload *pb.EventPayload) bool {
	switch eventType {
	case "message.deleted", "button.clicked", "scheduled":
		return false
	}
	name := strings.ReplaceAll(eventType, ".", "_")
	if !validate.IsEventType(eventType) && validate.IsAdapterEventType(eventType) {
		name = "adapter_event"
	}
	message := payload.ProtoReflect()
	field := message.WhichOneof(message.Descriptor().Oneofs().ByName("kind"))
	return field != nil && string(field.Name()) == name && message.Get(field).Message().IsValid()
}

// BeforeSend 顺序运行改写 Hook；nil Chain 表示沿用当前 Chain，错误立即拒绝本次发送。
func (h *Runner) BeforeSend(ctx context.Context, op pb.SendOperation, edited string, target *pb.Target, chain *pb.MessageChain, parent *router.Invocation, check func(*pb.MessageChain) *pb.ErrorInfo) (*pb.MessageChain, *pb.ErrorInfo) {
	for _, candidate := range h.candidates(pb.HookPhase_HOOK_PHASE_BEFORE_SEND) {
		if !h.current(candidate) {
			continue
		}
		trace, _ := hex.DecodeString(wire.TraceID(ctx))
		hookCtx, span := tracing.Start(ctx, hookStep(candidate, "hook.before_send", target), trace)
		safe := func() (safe *pb.ErrorInfo) {
			defer func() { span.End(tracing.Result(wire.Response{Err: safe}, nil)) }()
			request := &pb.BeforeSendRequest{
				RouteId: candidate.route.GetRouteId(), Context: invocationContext(parent, true),
				Target: target, Chain: chain, Operation: op, EditedPlatformMessageId: editedMessageID(op, edited),
			}
			result := &pb.BeforeSendResult{}
			if safe := call(hookCtx, candidate, request, result, parent, true); safe != nil {
				return safe
			}
			if result.Chain != nil {
				if safe := check(result.Chain); safe != nil {
					return safe
				}
				chain = result.Chain
			}
			return nil
		}()
		if safe != nil {
			return nil, safe
		}

	}
	return chain, nil
}

// invocationContext 投影父调用保留的 Actor、目标和作用域，并写入本次发送禁令。
func invocationContext(parent *router.Invocation, forbidden bool) *pb.InvocationContext {
	trusted := &pb.InvocationContext{SendForbidden: forbidden}
	if parent != nil {
		if parent.ProfileID != "default" {
			trusted.ProfileId = parent.ProfileID
		}
		trusted.Actor = parent.Event.GetActor()
		trusted.DefaultTarget = parent.DefaultTarget
		trusted.ChatType = parent.Event.GetChatType()
		trusted.Scopes = slices.Clone(parent.Scopes)
		if parent.PluginID != "" {
			trusted.PluginChain = append(slices.Clone(parent.Chain), parent.PluginID)
		}
	}
	return trusted
}

// editedMessageID 只在编辑操作中返回原平台消息 ID。
func editedMessageID(op pb.SendOperation, edited string) *string {
	if op == pb.SendOperation_SEND_OPERATION_EDIT {
		return proto.String(edited)
	}
	return nil
}

// call 在当前插件 Session 执行 Hook 并解码结果，出站调用继承 Core 的递归发送禁令。
func call(ctx context.Context, candidate candidate, request, result proto.Message, parent *router.Invocation, forbidden bool) *pb.ErrorInfo {
	// 1. 附件只在 Core 内保存；出站调用的附件和协议上下文均携带禁令。
	trusted := invocationContext(parent, forbidden)
	invocation := &router.Invocation{Definitions: adapter.EventDefinitions(ctx), ProfileID: "default", PluginID: candidate.caller.PluginID, RouteID: candidate.route.GetRouteId(), Chain: trusted.PluginChain, Scopes: trusted.Scopes, SendForbidden: forbidden, Depth: 1}
	if parent != nil {
		invocation.Definitions = parent.Definitions
		invocation.Event = parent.Event
		invocation.DefaultTarget = parent.DefaultTarget
		invocation.TraceID = parent.TraceID
		invocation.Depth = parent.Depth + 1
		invocation.ProfileID, invocation.Root = parent.ProfileID, parent.Root
	}
	if parent == nil {
		invocation.TraceID, _ = hex.DecodeString(wire.TraceID(ctx))
	}

	defer invocation.Begin()()
	encoded, err := proto.Marshal(request)
	if err != nil {
		return failure(pb.ErrorCode_ERROR_CODE_INTERNAL, "encode hook request: "+err.Error())
	}
	response, err := candidate.plugin.Call(ctx, wire.Request{
		Target: candidate.route.GetRouteId(), Attach: invocation, TraceID: invocation.TraceID,
		Payload: wire.Payload{Encoding: pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF, SchemaID: validate.SchemaID(request), SchemaVersion: schemaVersion, Bytes: encoded},
	})
	if response.Err != nil {
		return response.Err
	}
	if err != nil {
		var callError *wire.CallError
		if errors.As(err, &callError) {
			return callError.ErrorInfo
		}
		code := pb.ErrorCode_ERROR_CODE_INTERNAL
		if errors.Is(err, context.Canceled) {
			code = pb.ErrorCode_ERROR_CODE_CANCELLED
		} else if errors.Is(err, context.DeadlineExceeded) {
			code = pb.ErrorCode_ERROR_CODE_DEADLINE_EXCEEDED
		}
		return failure(code, err.Error())
	}

	// 2. 插件返回值是信任边界，须匹配本阶段的响应类型。
	payload := response.Payload
	if payload.Encoding != pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF || payload.SchemaID != validate.SchemaID(result) || payload.SchemaVersion != schemaVersion {
		return failure(pb.ErrorCode_ERROR_CODE_INTERNAL, fmt.Sprintf("expected %s protobuf schema version 1", result.ProtoReflect().Descriptor().Name()))
	}
	if err := proto.Unmarshal(payload.Bytes, result); err != nil {
		return failure(pb.ErrorCode_ERROR_CODE_INTERNAL, "decode hook result: "+err.Error())
	}
	return nil
}

// failure 构造 Hook 调用的安全错误。
func failure(code pb.ErrorCode, message string) *pb.ErrorInfo {
	return &pb.ErrorInfo{Code: code, SafeMessage: message}
}

// hookStep 保存登记的路由和已选目标，供入站、改写及观察共用。
func hookStep(candidate candidate, operation string, target *pb.Target) tracing.Step {
	return tracing.Step{Category: tracing.Hook, Operation: operation, Name: candidate.route.GetRouteId(),
		Source: candidate.caller.PluginID, Target: tracing.Target(target)}
}
