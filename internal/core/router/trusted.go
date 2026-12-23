package router

import (
	"time"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/adapter"
	"google.golang.org/protobuf/proto"
)

// trustedEvent 分离来源绑定与可改写载荷；每条分发链独占其副本。
// retained 只在链开始时更新权限，此后不交给 Prepare 或插件。
type trustedEvent struct {
	definitions     *adapter.Definitions
	recipient       string // Core 定向菜单通知，只交付指定插件。
	dispatch        *dispatchState
	retained        *pb.Event
	payload         *pb.EventPayload
	invocation      *Invocation // 最近一次 Handler 的可信附件，自动回复继承。
	finished        []func()    // 本条事件及自动回复结束后释放根调用。
	commandConsumed bool        // 当前分发链的命令层消费结果，不接受插件回写。
	key             dispatchKey // 按接纳时的目标和 Actor 排序，零值允许并发。
	deadline        time.Time   // 排队时保留调用方期限，出队时取它与分发期限的较早者。
}

// retainEvent 复制 Adapter 事件并将平台来源绑定与允许 Hook 改写的载荷分开保存。
func retainEvent(ev *pb.Event) *trustedEvent {
	retained := proto.CloneOf(ev)
	payload := retained.EventPayload
	bindings := &pb.EventPayload{}
	switch p := payload.GetKind().(type) {
	case *pb.EventPayload_MessageCreated:
		bindings.Kind = &pb.EventPayload_MessageCreated{MessageCreated: &pb.MessageCreatedPayload{PlatformMessageId: p.MessageCreated.GetPlatformMessageId()}}
		p.MessageCreated.PlatformMessageId = ""
	case *pb.EventPayload_MessageEdited:
		bindings.Kind = &pb.EventPayload_MessageEdited{MessageEdited: &pb.MessageEditedPayload{PlatformMessageId: p.MessageEdited.GetPlatformMessageId()}}
		p.MessageEdited.PlatformMessageId = ""
	case *pb.EventPayload_ReactionAdded:
		bindings.Kind = &pb.EventPayload_ReactionAdded{ReactionAdded: &pb.ReactionAddedPayload{PlatformMessageId: p.ReactionAdded.GetPlatformMessageId()}}
		p.ReactionAdded.PlatformMessageId = ""
	case *pb.EventPayload_MessageDeleted, *pb.EventPayload_ButtonClicked, *pb.EventPayload_Scheduled, *pb.EventPayload_CommandInvoked:
		bindings = payload
		payload = nil
	}
	retained.EventPayload = bindings
	return &trustedEvent{retained: retained, payload: payload}
}

// rebuild 重建插件可见事件，使用原平台来源覆盖业务载荷中相应的绑定字段。
func (e *trustedEvent) rebuild() *pb.Event {
	ev := proto.CloneOf(e.retained)
	bindings := ev.EventPayload
	ev.EventPayload = proto.CloneOf(e.payload)

	// 来源绑定按原分支恢复，零值也覆盖业务副本提供的同名字段。
	switch p := bindings.GetKind().(type) {
	case *pb.EventPayload_MessageCreated:
		body := &pb.MessageCreatedPayload{}
		if current := ev.EventPayload.GetMessageCreated(); current != nil {
			body = current
		}
		body.PlatformMessageId = p.MessageCreated.GetPlatformMessageId()
		ev.EventPayload = &pb.EventPayload{Kind: &pb.EventPayload_MessageCreated{MessageCreated: body}}
	case *pb.EventPayload_MessageEdited:
		body := &pb.MessageEditedPayload{}
		if current := ev.EventPayload.GetMessageEdited(); current != nil {
			body = current
		}
		body.PlatformMessageId = p.MessageEdited.GetPlatformMessageId()
		ev.EventPayload = &pb.EventPayload{Kind: &pb.EventPayload_MessageEdited{MessageEdited: body}}
	case *pb.EventPayload_ReactionAdded:
		body := &pb.ReactionAddedPayload{}
		if current := ev.EventPayload.GetReactionAdded(); current != nil {
			body = current
		}
		body.PlatformMessageId = p.ReactionAdded.GetPlatformMessageId()
		ev.EventPayload = &pb.EventPayload{Kind: &pb.EventPayload_ReactionAdded{ReactionAdded: body}}
	case *pb.EventPayload_MessageDeleted, *pb.EventPayload_ButtonClicked, *pb.EventPayload_Scheduled, *pb.EventPayload_CommandInvoked:
		ev.EventPayload = bindings
	}
	return ev
}
