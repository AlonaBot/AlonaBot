package adapter

import "github.com/AlonaBot/AlonaBot/sdk/message"

// MessageCreated 设置标准事件类型与载荷，保留基础事件的来源和关联信息。
func MessageCreated(base message.Event, payload message.CreatedPayload) *message.Event {
	base.Type = "message.created"
	base.Payload = &payload
	return &base
}

// MessageEdited 设置标准事件类型与载荷，保留基础事件的来源和关联信息。
func MessageEdited(base message.Event, payload message.EditedPayload) *message.Event {
	base.Type = "message.edited"
	base.Payload = &payload
	return &base
}

// MessageDeleted 设置标准事件类型与载荷，保留基础事件的来源和关联信息。
func MessageDeleted(base message.Event, payload message.DeletedPayload) *message.Event {
	base.Type = "message.deleted"
	base.Payload = &payload
	return &base
}

// MemberJoined 设置标准事件类型与载荷，保留基础事件的来源和关联信息。
func MemberJoined(base message.Event, payload message.MemberPayload) *message.Event {
	base.Type = "member.joined"
	base.Payload = &payload
	return &base
}

// MemberLeft 设置标准事件类型与载荷，保留基础事件的来源和关联信息。
func MemberLeft(base message.Event, payload message.MemberPayload) *message.Event {
	base.Type = "member.left"
	base.Payload = &payload
	return &base
}

// ReactionAdded 设置标准事件类型与载荷，保留基础事件的来源和关联信息。
func ReactionAdded(base message.Event, payload message.ReactionAddedPayload) *message.Event {
	base.Type = "reaction.added"
	base.Payload = &payload
	return &base
}

// ButtonClicked 设置标准事件类型与载荷，保留基础事件的来源和关联信息。
func ButtonClicked(base message.Event, payload message.ButtonClickedPayload) *message.Event {
	base.Type = "button.clicked"
	base.Payload = &payload
	return &base
}
