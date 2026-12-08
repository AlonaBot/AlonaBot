package wire

import (
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
)

// ValidateAdapterEvent 核对 Adapter 上报的标准事件类型与载荷。扩展事件由冻结的定义校验。
func ValidateAdapterEvent(ev *pb.Event) *validate.Error {
	if validate.IsEventType(ev.GetEventType()) && !adapterEventPayload(ev) {
		return &validate.Error{
			Code:    pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT,
			Message: "unsupported adapter event type or mismatched payload",
		}
	}
	return nil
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
