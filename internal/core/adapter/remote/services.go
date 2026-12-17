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

// serviceRequest 处理 Adapter 上报事件、保存游标和报告故障的请求。
// 请求必须来自实例当前使用的 Session，并带有本次启动的代次。
// 管理端注入事件时，expected 指向它原先选中的实例。
// 注入事件不能登记平台媒体，也不会更新平台游标。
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

	// 2. 加锁后核对 Session 和实例的启动代次。
	// 从检查到保存状态都不放锁，避免中途停机或重启换掉实例。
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

	// 3. 按服务区分批量交付、显式游标更新与主动报告故障。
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

// deliverUpdate 校验并接收一批平台事件。调用方必须持有 Process.mu。
// 校验或保存失败时，整批事件都不会入队。
// 返回值按原事件顺序报告是否入队，不等待 Handler 执行完成。
// 注入事件时保留原来的平台游标。
func (p *Process) deliverUpdate(ctx context.Context, entry *instance, r *pb.AdapterDeliverRequest, injected bool) wire.Response {
	if len(r.Events) == 0 {
		return serviceError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "an adapter update requires at least one event")
	}

	// 1. 校验所有事件，收集它们带来的会话和菜单变化。
	// 只要有一条不合法，整批都不登记媒体、不保存游标、不入队。
	observations := make([]chat.AdapterObservation, len(r.Events))
	for index, ev := range r.Events {
		if err := p.validateDelivery(entry, ev, injected); err != nil {
			return serviceError(err.Code, fmt.Sprintf("event %d: %s", index, err.Message))
		}
		observations[index] = p.observeDelivery(entry, ev)
	}

	// 2. 在同一个事务里保存这批事件更新的会话和菜单，以及平台游标。
	// 没传游标就保留旧值，传空字节才清空。
	// 事务提交成功后，下面才会尝试把事件放进队列。
	cursor := r.UpdateCursor
	if injected {
		cursor = nil
	}
	if err := p.opt.Store.RecordAdapterUpdate(ctx, p.opt.PluginID, entry.id, cursor, observations); err != nil {
		return serviceError(pb.ErrorCode_ERROR_CODE_INTERNAL, err.Error())
	}

	// 3. 由 Core 补上事件 ID 和实例能力，再按顺序尝试入队。
	// 某条没入队，就把它标为 false，继续尝试下一条。不会回滚游标，也不会重放这批事件。
	// 如果进程在提交后退出，尚未入队的事件可能丢失。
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

// validateDelivery 用当前实例注册时的声明校验事件。
// 校验阶段不登记媒体，也不写状态库。injected 为 true 时，事件不能携带待登记的平台文件。
func (p *Process) validateDelivery(entry *instance, ev *pb.Event, injected bool) *validate.Error {
	invalid := func(message string) *validate.Error {
		return &validate.Error{Code: pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, Message: message}
	}

	// 1. 检查事件中的 Adapter、实例和账号是否与上报它的实例一致。
	id := entry.id
	if ev == nil || ev.GetAdapterId() != p.opt.AdapterID || ev.GetAdapterInstanceId() != id || ev.GetAccountId() != entry.account {
		return invalid("adapter instance or event identity mismatch")
	}

	// 2. 检查扩展里的消息、媒体、引用和按钮。
	// 引用必须属于对应会话。管理端注入的事件不能带来新的平台媒体。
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

	// 3. 检查事件类型及其必填字段。
	// 有会话目标时，验证会话属于当前账号，聊天类型也与事件一致。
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

	// 4. 检查标准事件内的消息链。链里带有消息快照时，也要校验它的会话。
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

// observeDelivery 从已校验事件构造待保存的会话和菜单记录。
// 无会话的事件不生成这些记录。只有机器人自己的进退群事件才会更改它的成员状态。
func (p *Process) observeDelivery(entry *instance, ev *pb.Event) chat.AdapterObservation {
	// 1. 只有带会话目标的事件才补充会话目录；账号级事件不生成会话。
	var observed *chat.Chat
	if ev.Target != nil {
		observed = &chat.Chat{AdapterID: p.opt.AdapterID, ChatID: ev.Target.ChatId, Title: ev.GetChatTitle(), InstanceID: entry.id}
		observed.ChatType, _, _ = strings.Cut(ev.Target.ChatId, ":")
	}

	// 2. 如果这个实例支持菜单，就记录菜单所在的会话。
	// 单独识别机器人自己的进退群事件，普通成员进退不改机器人的成员状态。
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
