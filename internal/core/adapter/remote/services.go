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
		id = r.InstanceId
	case *pb.AdapterCursorRequest:
		id = r.InstanceId
	case *pb.AdapterStatusRequest:
		id = r.InstanceId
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
	if ctx.Err() != nil || p.session == nil || caller != p.caller || entry == nil || !entry.running || entry.session != p.session.Session {
		return invalid()
	}

	// 2. 仅对当前 Session 拥有的在线实例执行服务。
	switch r := request.(type) {
	case *pb.AdapterDeliverRequest:
		return p.deliverEvent(ctx, entry, r, expected != nil, invalid)
	case *pb.AdapterCursorRequest:
		if err := p.opt.Store.PutAdapterCursor(ctx, p.opt.PluginID, id, r.Cursor, nil, nil, nil); err != nil {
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

// deliverEvent 在 Process 锁内校验并持久化事件，再交给 Core。injected 为 true 时禁止登记平台媒体，并保留平台游标。
func (p *Process) deliverEvent(ctx context.Context, entry *instance, r *pb.AdapterDeliverRequest, injected bool, invalid func() wire.Response) wire.Response {
	// 1. 核对事件归属与平台资源，再允许更新会话目录和游标。
	id := r.InstanceId
	ev := r.Event
	if ev == nil || ev.GetAdapterId() != p.opt.AdapterID || ev.GetAdapterInstanceId() != id || ev.GetAccountId() != entry.account {
		return invalid()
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
		return serviceError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, err.Error())
	}

	if ev.Target == nil && ev.ChatTitle != nil {
		slog.Warn(fmt.Sprintf("Rejected a chat title from adapter %s because the event has no target", p.opt.AdapterID), "adapter_id", p.opt.AdapterID, "chat_id", ev.GetTarget().GetChatId())
		return serviceError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "chat_title requires target")
	}
	if _, known := pb.ChatType_name[int32(ev.ChatType)]; !known || (ev.Target == nil && ev.ChatType != pb.ChatType_CHAT_TYPE_UNSPECIFIED) {
		return serviceError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "chat_type must be known and requires target")
	}
	if !adapterEventPayload(ev) && validate.IsEventType(ev.GetEventType()) {
		return serviceError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "unsupported adapter event type or mismatched payload")
	}
	if target := ev.Target; target != nil {
		if target.AdapterId != p.opt.AdapterID || target.AdapterInstanceId != id || target.AccountId != entry.account {
			return invalid()
		}
		_, chatType, _, _, err := message.ParseSID(message.SessionFromProto(target))
		if err != nil {
			return serviceError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, err.Error())
		}
		if chatType != ev.ChatType {
			return serviceError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "target chat type does not match the event")
		}
	}
	if actor := ev.Actor; actor != nil && actor.GetAdapterInstanceId() != id {
		return invalid()
	}
	for _, chain := range eventChains(ev) {
		if chain == nil {
			continue
		}
		if err := validate.IncomingChain(chain); err != nil {
			return serviceError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, err.Error())
		}
		if err := validate.IncomingSnapshots(chain, ev.Target); err != nil {
			return serviceError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, err.Error())
		}
	}

	// 2. 记录会话和成员变化；调试注入只观察事件，平台交付同时推进游标。
	var observed *chat.Chat
	if ev.Target != nil {
		observed = &chat.Chat{AdapterID: p.opt.AdapterID, ChatID: ev.Target.ChatId, Title: ev.GetChatTitle(), InstanceID: id}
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
	var persistenceError error
	if injected {
		persistenceError = p.opt.Store.ObserveAdapterEvent(ctx, p.opt.PluginID, id, observed, menu, membership)
	} else {
		persistenceError = p.opt.Store.PutAdapterCursor(ctx, p.opt.PluginID, id, r.Cursor, observed, menu, membership)
	}
	if err := persistenceError; err != nil {
		return serviceError(pb.ErrorCode_ERROR_CODE_INTERNAL, err.Error())
	}

	// 3. Core 重建可信事件字段，只保留本 Session 声明的平台权限及其展开结果。
	ev = proto.Clone(ev).(*pb.Event)
	ev.EventId = p.event(entry, ev.EventType).EventId
	ev.SourceKind = pb.EventSourceKind_EVENT_SOURCE_KIND_ADAPTER
	ev.Capabilities = entry.capabilities
	if ev.Actor != nil {
		ev.Actor.Permissions = p.platformPermissions(id, ev.Actor.Permissions)
	}
	err := p.deliver(ctx, entry, ev)
	if err != nil && !errors.Is(err, adapter.ErrQueueFull) {
		return serviceError(pb.ErrorCode_ERROR_CODE_INTERNAL, err.Error())
	}
	return serviceResponse(&pb.AdapterDeliverResponse{Accepted: err == nil})
}

// adapterEventPayload 只接受平台事件，并核对类型与载荷的唯一分支。
func adapterEventPayload(ev *pb.Event) bool {
	switch ev.EventType {
	case "message.created":
		return ev.GetEventPayload().GetMessageCreated() != nil
	case "message.edited":
		return ev.GetEventPayload().GetMessageEdited() != nil
	case "message.deleted":
		return ev.GetEventPayload().GetMessageDeleted() != nil
	case "button.clicked":
		return ev.GetEventPayload().GetButtonClicked() != nil
	case "member.joined":
		return ev.GetEventPayload().GetMemberJoined() != nil
	case "member.left":
		return ev.GetEventPayload().GetMemberLeft() != nil
	case "reaction.added":
		return ev.GetEventPayload().GetReactionAdded() != nil
	default:
		return false
	}
}
