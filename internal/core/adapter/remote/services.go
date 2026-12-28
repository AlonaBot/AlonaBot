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
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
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

// serviceRequest 处理 Adapter 上报事件、保存游标和报告账号状态的请求。
// 请求必须来自实例当前使用的 Session，并带有本次启动的代次。
// 管理端注入事件时，expected 指向它原先选中的实例。
// 注入事件不能登记平台媒体，也不会更新平台游标。
func (p *Process) serviceRequest(ctx context.Context, caller router.Caller, in *wire.Inbound, expected *instance) wire.Response {
	// 1. 只从安装包自己的请求里读取实例号和启动代次。
	// 不属于本安装包的调用者在解析请求前就被拒绝。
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

	// 2. 确认请求仍属于正在运行的那次启动。
	// 把实例锁持有到处理结束，避免停机或重启在检查后换掉处理对象。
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

	// 3. 让刚通过核验的实例接收事件、保存游标或停止运行。
	// 三类请求都用上面锁定的实例，不会再按实例 ID 查找。
	switch r := request.(type) {
	case *pb.AdapterDeliverRequest:
		return p.deliverUpdate(ctx, entry, r, expected != nil)
	case *pb.AdapterCursorRequest:
		if err := p.opt.Store.PutAdapterCursor(ctx, p.opt.PluginID, id, r.Cursor); err != nil {
			return serviceError(pb.ErrorCode_ERROR_CODE_INTERNAL, err.Error())
		}
		return serviceResponse(&pb.AdapterCursorResponse{})
	case *pb.AdapterStatusRequest:
		switch r.State {
		case pb.AdapterInstanceState_ADAPTER_INSTANCE_STATE_RUNNING:
			if entry.reconnecting != nil {
				entry.reconnecting = nil
				entry.logAccount("connected", nil)
			}
		case pb.AdapterInstanceState_ADAPTER_INSTANCE_STATE_RECONNECTING:
			if r.SafeError == nil {
				return serviceError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "a reconnecting adapter instance requires an error")
			}
			wasConnected := entry.reconnecting == nil
			entry.reconnecting = r.SafeError
			if wasConnected {
				entry.logAccount("disconnected and is reconnecting", nil)
			}
		case pb.AdapterInstanceState_ADAPTER_INSTANCE_STATE_FAILED:
			entry.enabled = false
			if err := p.offline(ctx, entry, pb.BotOfflineReason_BOT_OFFLINE_REASON_INSTANCE_FAILED, r.SafeError); err != nil && !errors.Is(err, adapter.ErrQueueFull) {
				return serviceError(pb.ErrorCode_ERROR_CODE_INTERNAL, err.Error())
			}
		default:
			return serviceError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "unsupported adapter instance state")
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

	// 1. 把同一次平台更新作为一批校验，任何一条不合法就拒绝整批。
	// 这一阶段只收集待保存的变更，不登记媒体，也不投递事件。
	observations := make([]chat.AdapterObservation, len(r.Events))
	for index, ev := range r.Events {
		if err := p.validateDelivery(entry, ev, injected); err != nil {
			return serviceError(err.Code, fmt.Sprintf("event %d: %s", index, err.Message))
		}
		observations[index] = p.observeDelivery(entry, ev)
	}

	// 2. 在同一事务中保存会话、菜单和平台游标。
	// 写库失败时撤销这批变更，保留旧游标。
	// 没传游标就保留旧值；传空字节才清空。管理端注入不推进游标。
	cursor := r.UpdateCursor
	if injected {
		cursor = nil
	}
	if err := p.opt.Store.RecordAdapterUpdate(ctx, p.opt.PluginID, entry.id, cursor, observations); err != nil {
		return serviceError(pb.ErrorCode_ERROR_CODE_INTERNAL, err.Error())
	}

	// 3. 事务提交后，才把事件按原顺序交给 Core 的内存队列。
	// 没入队的事件标为 false，不阻断下一条，也不回退游标或重放。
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
		err := p.deliver(ctx, entry, ev, !injected)
		admissions[index] = err == nil
		if err != nil && !errors.Is(err, adapter.ErrQueueFull) {
			slog.Warn(fmt.Sprintf("Core could not enqueue %s event %d from a committed update for %s/%s: %v", ev.EventType, index, p.opt.AdapterID, entry.id, err), "plugin_id", p.opt.PluginID, "instance_id", entry.id, "event_index", index, "error", err)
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

	// 1. 先确认事件确实来自这个账号，再读取载荷里的资源。
	// Adapter、实例或账号有一项不符，就拒绝整个事件。
	id := entry.id
	if ev == nil || ev.GetAdapterId() != p.opt.AdapterID || ev.GetAdapterInstanceId() != id || ev.GetAccountId() != entry.account {
		return invalid("adapter instance or event identity mismatch")
	}

	// 2. 按注册声明找到扩展载荷里的资源，对它们也执行标准入站检查。
	// 资源在扩展里不能绕过会话归属限制；管理端注入也不能借此登记平台媒体。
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

	// 3. 校验标准事件的信封和消息内容，不接受从别的实例或会话带进来的数据。
	// 有会话目标时，目标必须属于当前账号，聊天类型也必须与事件一致。
	// 标准消息链及其快照都通过检查后，事件才可交给后续保存阶段。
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

// observeDelivery 从已校验事件构造待保存的会话和菜单记录。
// 无会话的事件不生成这些记录。只有机器人自己的进退群事件才会更改它的成员状态。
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
