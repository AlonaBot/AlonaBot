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

// serviceRequest 核对 caller 的组件和 Session 以及请求中的实例启动代次，再执行业务服务。
// expected 非 nil 时绑定管理端已选中的注入实例，禁止登记平台媒体且不推进平台游标。
// 过期的启动代次或已结束的请求不会更改当前实例、持久目录和游标。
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

	// 2. 在实例锁内核对当前登记和启动代次，防止停止或重启发生在核验与状态提交之间。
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

// deliverUpdate 在调用方持有 Process 锁时验证 r 的整个事件列表，再提交观察状态并按原序尝试入队。
// 校验或状态提交失败时不入队。提交后返回与原事件位置一一对应的接纳结果；
// false 不回滚游标，成功也不等待 Handler 执行完成。injected 始终保留真实平台游标。
func (p *Process) deliverUpdate(ctx context.Context, entry *instance, r *pb.AdapterDeliverRequest, injected bool) wire.Response {
	if len(r.Events) == 0 {
		return serviceError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "an adapter update requires at least one event")
	}

	// 1. 先核对每条事件并计算观察结果，不登记媒体、不写游标、不入队。
	// 这样无效的后续事件不会让前一条事件及其游标提前生效。
	observations := make([]chat.AdapterObservation, len(r.Events))
	for index, ev := range r.Events {
		if err := p.validateDelivery(entry, ev, injected); err != nil {
			return serviceError(err.Code, fmt.Sprintf("event %d: %s", index, err.Message))
		}
		observations[index] = p.observeDelivery(entry, ev)
	}

	// 2. 在同一个事务中提交整批观察与可选游标。保留 nil 的缺省语义，与显式清空区分。
	cursor := r.UpdateCursor
	if injected {
		cursor = nil
	}
	if err := p.opt.Store.RecordAdapterUpdate(ctx, p.opt.PluginID, entry.id, cursor, observations); err != nil {
		return serviceError(pb.ErrorCode_ERROR_CODE_INTERNAL, err.Error())
	}

	// 3. 游标已提交；按本实例重建可信事件元数据并记录逐项接纳。
	// 队列拒绝不回滚、不重放，也不中断后续投递；提交后进程退出仍可能丢失未入队事件。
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

// validateDelivery 对照当前实例及其冻结扩展声明验证 ev；不修改字段、不登记资源、不写持久状态。
// injected 不接受新登记的平台文件；按事件归属校验会话、Actor、资源引用和标准载荷。
func (p *Process) validateDelivery(entry *instance, ev *pb.Event, injected bool) *validate.Error {
	invalid := func(message string) *validate.Error {
		return &validate.Error{Code: pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, Message: message}
	}

	// 1. 确认事件声明的适配器、实例和账号归属，先拒绝身份错配。
	id := entry.id
	if ev == nil || ev.GetAdapterId() != p.opt.AdapterID || ev.GetAdapterInstanceId() != id || ev.GetAccountId() != entry.account {
		return invalid("adapter instance or event identity mismatch")
	}

	// 2. 按冻结定义校验扩展资源的结构和目标；管理端注入不能登记平台媒体。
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

	// 3. 校验事件信封及会话、发起者归属，不允许载荷描述其他实例。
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

	// 4. 核对标准消息链及其会话快照；全部校验完成前不允许入站写入。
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

// observeDelivery 从已校验事件提取会话目录、菜单关系与机器人自身成员变化，不写状态库。
// 普通成员进退群不更改 Bot 的身份；没有会话目标的账号事件不产生会话观察。
func (p *Process) observeDelivery(entry *instance, ev *pb.Event) chat.AdapterObservation {
	// 1. 只有带会话目标的事件才补充会话目录；账号级事件不生成会话。
	var observed *chat.Chat
	if ev.Target != nil {
		observed = &chat.Chat{AdapterID: p.opt.AdapterID, ChatID: ev.Target.ChatId, Title: ev.GetChatTitle(), InstanceID: entry.id}
		observed.ChatType, _, _ = strings.Cut(ev.Target.ChatId, ":")
	}

	// 2. 为支持菜单的实例记录会话关系，只将机器人自身进退群视为成员变化。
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
