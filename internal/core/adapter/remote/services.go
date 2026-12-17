package remote

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/AlonaBot/AlonaBot/contracts/message"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/adapter"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/core/state/chat"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"google.golang.org/protobuf/proto"
)

// Services 注册只对本安装包开放的交付、游标与故障服务。
func (p *Process) Services(m *router.Mux) {
	m.Handle(wire.ServiceCoreAdapterDeliver, p.service)
	m.Handle(wire.ServiceCoreAdapterCursor, p.service)
	m.Handle(wire.ServiceCoreAdapterStatus, p.service)
}

// serviceError 构造仅含安全错误的 Adapter 服务响应。
func serviceError(code pb.ErrorCode, message string) wire.Response {
	return wire.Response{Err: &pb.ErrorInfo{Code: code, SafeMessage: message}}
}

// serviceResponse 将 Protobuf 结果编码为服务响应，编码失败时返回内部错误。
func serviceResponse(message proto.Message) wire.Response {
	out, err := payload(message)
	if err != nil {
		return serviceError(pb.ErrorCode_ERROR_CODE_INTERNAL, err.Error())
	}
	return wire.Response{Payload: out}
}

// service 接收实际 Adapter Session 的请求，允许交付推进平台游标。
func (p *Process) service(ctx context.Context, caller router.Caller, in *wire.Inbound) wire.Response {
	return p.serviceRequest(ctx, caller, in, nil)
}

// serviceRequest 按当前 Session 与账号归属校验交付、游标和故障请求，再持久化状态或交付可信事件。
// expected 非 nil 时绑定调试注入的实例身份，禁止登记平台媒体且不推进平台游标；nil 时接收 Adapter 请求。
func (p *Process) serviceRequest(ctx context.Context, caller router.Caller, in *wire.Inbound, expected *instance) wire.Response {
	// 1. 身份先于载荷处理；无权调用者不会得到实例信息。
	if caller.PluginID != p.opt.PluginID {
		return serviceError(pb.ErrorCode_ERROR_CODE_PERMISSION_DENIED, "caller does not own adapter process")
	}
	var id string
	var generation uint64
	var request proto.Message
	switch in.Target {
	case wire.ServiceCoreAdapterDeliver:
		request = &pb.AdapterDeliverRequest{}
	case wire.ServiceCoreAdapterCursor:
		request = &pb.AdapterCursorRequest{}
	case wire.ServiceCoreAdapterStatus:
		request = &pb.AdapterStatusRequest{}
	}
	if err := decode(in.Payload, request); err != nil {
		return serviceError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, err.Error())
	}
	switch r := request.(type) {
	case *pb.AdapterDeliverRequest:
		id, generation = r.InstanceId, r.InstanceGeneration
	case *pb.AdapterCursorRequest:
		id, generation = r.InstanceId, r.InstanceGeneration
	case *pb.AdapterStatusRequest:
		id, generation = r.InstanceId, r.InstanceGeneration
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	entry := p.instances[id]
	invalid := func() wire.Response {
		slog.Warn(fmt.Sprintf("Rejected an invalid event from instance %s of component %s", id, p.opt.PluginID), "plugin_id", p.opt.PluginID, "instance_id", id)
		return serviceError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "adapter instance or event identity mismatch")
	}
	if expected != nil && entry != expected {
		return invalid()
	}
	if p.session == nil || caller != p.caller || entry == nil || !entry.running || entry.session != p.session.Session {
		return invalid()
	}

	if generation != entry.generation {
		return serviceError(pb.ErrorCode_ERROR_CODE_UNAVAILABLE, "adapter instance generation changed")
	}

	if err := ctx.Err(); err != nil {
		code := pb.ErrorCode_ERROR_CODE_CANCELLED
		if errors.Is(err, context.DeadlineExceeded) {
			code = pb.ErrorCode_ERROR_CODE_DEADLINE_EXCEEDED
		}
		return serviceError(code, err.Error())
	}

	// 2. 仅对当前 Session 拥有的在线实例执行服务。
	switch r := request.(type) {
	case *pb.AdapterDeliverRequest:
		return p.deliverUpdate(ctx, entry, r, expected != nil)
	case *pb.AdapterCursorRequest:
		if err := p.opt.Store.PutAdapterCursor(ctx, p.opt.PluginID, id, r.Cursor); err != nil {
			return serviceError(pb.ErrorCode_ERROR_CODE_INTERNAL, err.Error())
		}
		return serviceResponse(&pb.AdapterCursorResponse{})
	case *pb.AdapterStatusRequest:
		if r.State != pb.AdapterInstanceState_ADAPTER_INSTANCE_STATE_FAILED {
			return serviceError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "unsupported adapter instance state")
		}
		entry.enabled = false
		if err := p.offline(ctx, entry, pb.BotOfflineReason_BOT_OFFLINE_REASON_INSTANCE_FAILED, r.SafeError); err != nil && !errors.Is(err, adapter.ErrQueueFull) {
			return serviceError(pb.ErrorCode_ERROR_CODE_INTERNAL, err.Error())
		}
		return serviceResponse(&pb.AdapterStatusResponse{})
	}
	panic("unreachable adapter service")
}

// deliverUpdate 在 Process 锁内完整验证一次平台更新，再提交状态并按顺序尝试入队。
func (p *Process) deliverUpdate(ctx context.Context, entry *instance, r *pb.AdapterDeliverRequest, injected bool) wire.Response {
	if len(r.Events) == 0 {
		return serviceError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "an adapter update requires at least one event")
	}

	// 1. 验证批次；不能在这里写游标、登记资源或投递事件。
	observations := make([]chat.AdapterObservation, len(r.Events))
	for index, ev := range r.Events {
		if err := p.validateDelivery(entry, ev, injected); err != nil {
			return serviceError(err.Code, fmt.Sprintf("event %d: %s", index, err.Message))
		}
		observations[index] = p.observeDelivery(entry, ev)
	}

	// 2. 在同一个事务中提交整批观察结果和可选游标。
	cursor := r.UpdateCursor
	if injected {
		cursor = nil
	}
	if err := p.opt.Store.RecordAdapterUpdate(ctx, p.opt.PluginID, entry.id, cursor, observations); err != nil {
		return serviceError(pb.ErrorCode_ERROR_CODE_INTERNAL, err.Error())
	}

	// 3. 游标已提交，不因某项队列拒绝而重放或中断后续投递。
	admissions := make([]bool, len(r.Events))
	for index, ev := range r.Events {
		ev = proto.CloneOf(ev)
		ev.EventId = p.event(entry, ev.EventType).EventId
		ev.SourceKind = pb.EventSourceKind_EVENT_SOURCE_KIND_ADAPTER
		ev.Capabilities = entry.capabilities
		if ev.Actor != nil {
			ev.Actor.Permissions = p.platformPermissions(entry.id, ev.Actor.Permissions)
		}
		err := p.deliver(ctx, entry, ev)
		admissions[index] = err == nil
		if err != nil && !errors.Is(err, adapter.ErrQueueFull) {
			slog.Warn("Core could not enqueue an event from a committed adapter update", "plugin_id", p.opt.PluginID, "instance_id", entry.id, "event_index", index, "error", err)
		}
	}
	return serviceResponse(&pb.AdapterDeliverResponse{Admissions: admissions})
}

// validateDelivery 核对一条入站事件的实例身份、载荷和资源；不修改事件和状态。
func (p *Process) validateDelivery(entry *instance, ev *pb.Event, injected bool) *validate.Error {
	invalid := func(message string) *validate.Error {
		return &validate.Error{Code: pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, Message: message}
	}
	id := entry.id
	if ev == nil || ev.GetAdapterId() != p.opt.AdapterID || ev.GetAdapterInstanceId() != id || ev.GetAccountId() != entry.account {
		return invalid("adapter instance or event identity mismatch")
	}
	if err := entry.definitions.WalkEvent(ev, adapter.ResourceVisitor{
		Chain: func(chain *pb.MessageChain, target *pb.Target) error {
			if err := validate.IncomingChain(chain); err != nil {
				return err
			}
			return validate.IncomingSnapshots(chain, target)
		},
		Media: func(source *pb.MediaSource) error {
			if injected && source.GetIncomingRef() != nil {
				return errors.New("injected events cannot register incoming platform media")
			}
			return validate.IncomingChain(&pb.MessageChain{Segments: []*pb.Segment{{Data: &pb.Segment_Image{Image: &pb.ImageSegment{Source: source}}}}})
		},
		Reference: func(reference *pb.ReferenceSegment, target *pb.Target) error {
			return validate.IncomingSnapshots(&pb.MessageChain{Segments: []*pb.Segment{{Data: &pb.Segment_Reference{Reference: reference}}}}, target)
		},
		Buttons: func(buttons *pb.ButtonsSegment) error {
			return validate.IncomingChain(&pb.MessageChain{Segments: []*pb.Segment{{Data: &pb.Segment_Text{Text: &pb.TextSegment{Text: "resource"}}}, {Data: &pb.Segment_Buttons{Buttons: buttons}}}})
		},
	}); err != nil {
		return invalid(err.Error())
	}

	if ev.Target == nil && ev.ChatTitle != nil {
		return invalid("chat_title requires target")
	}
	if _, known := pb.ChatType_name[int32(ev.ChatType)]; !known || (ev.Target == nil && ev.ChatType != pb.ChatType_CHAT_TYPE_UNSPECIFIED) {
		return invalid("chat_type must be known and requires target")
	}
	if err := wire.ValidateAdapterEvent(ev); err != nil {
		return err
	}
	if target := ev.Target; target != nil {
		if target.AdapterId != p.opt.AdapterID || target.AdapterInstanceId != id || target.AccountId != entry.account {
			return invalid("adapter instance or event identity mismatch")
		}
		_, chatType, _, _, err := message.ParseSID(message.SessionFromProto(target))
		if err != nil {
			return invalid(err.Error())
		}
		if chatType != ev.ChatType {
			return invalid("target chat type does not match the event")
		}
	}
	if actor := ev.Actor; actor != nil && actor.GetAdapterInstanceId() != id {
		return invalid("adapter instance or event identity mismatch")
	}
	for _, chain := range eventChains(ev) {
		if chain == nil {
			continue
		}
		if err := validate.IncomingChain(chain); err != nil {
			return invalid(err.Error())
		}
		if err := validate.IncomingSnapshots(chain, ev.Target); err != nil {
			return invalid(err.Error())
		}
	}

	return nil
}

// observeDelivery 计算会话目录与菜单成员观察结果，不写入状态库。
func (p *Process) observeDelivery(entry *instance, ev *pb.Event) chat.AdapterObservation {
	var observed *chat.Chat
	if ev.Target != nil {
		observed = &chat.Chat{AdapterID: p.opt.AdapterID, ChatID: ev.Target.ChatId, Title: ev.GetChatTitle(), InstanceID: entry.id}
		observed.ChatType, _, _ = strings.Cut(ev.Target.ChatId, ":")
	}
	var menu *chat.CommandMenuChat
	var membership *bool
	if observed != nil && entry.commandMenu != nil {
		menu = &chat.CommandMenuChat{AdapterID: p.opt.AdapterID, AccountID: entry.account, ChatID: observed.ChatID, Active: true}
		if ev.EventType == "member.joined" && ev.GetEventPayload().GetMemberJoined().GetMemberExternalUserId() == entry.account {
			membership = proto.Bool(true)
		}
		if ev.EventType == "member.left" && ev.GetEventPayload().GetMemberLeft().GetMemberExternalUserId() == entry.account {
			membership = proto.Bool(false)
		}
	}
	return chat.AdapterObservation{Chat: observed, Menu: menu, Membership: membership}
}
