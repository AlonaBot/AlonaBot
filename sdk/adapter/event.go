package adapter

import (
	"github.com/AlonaBot/AlonaBot/sdk/event"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

// MessageCreated 返回将 base.Type 和 base.Payload 设为新消息标准事件的副本，其余字段保留。
func MessageCreated(base message.Event, payload message.CreatedPayload) *message.Event {
	base.Type = event.MessageCreatedName
	base.Payload = &payload
	return &base
}

// MessageEdited 返回将 base.Type 和 base.Payload 设为消息编辑标准事件的副本，其余字段保留。
func MessageEdited(base message.Event, payload message.EditedPayload) *message.Event {
	base.Type = event.MessageEditedName
	base.Payload = &payload
	return &base
}

// MessageDeleted 返回将 base.Type 和 base.Payload 设为消息删除标准事件的副本，其余字段保留。
func MessageDeleted(base message.Event, payload message.DeletedPayload) *message.Event {
	base.Type = event.MessageDeletedName
	base.Payload = &payload
	return &base
}

// MemberJoined 返回将 base.Type 和 base.Payload 设为成员加入标准事件的副本，其余字段保留。
func MemberJoined(base message.Event, payload message.MemberPayload) *message.Event {
	base.Type = event.MemberJoinedName
	base.Payload = &payload
	return &base
}

// MemberLeft 返回将 base.Type 和 base.Payload 设为成员离开标准事件的副本，其余字段保留。
func MemberLeft(base message.Event, payload message.MemberPayload) *message.Event {
	base.Type = event.MemberLeftName
	base.Payload = &payload
	return &base
}

// ReactionAdded 返回将 base.Type 和 base.Payload 设为消息回应标准事件的副本，其余字段保留。
func ReactionAdded(base message.Event, payload message.ReactionAddedPayload) *message.Event {
	base.Type = event.ReactionAddedName
	base.Payload = &payload
	return &base
}

// ButtonClicked 返回将 base.Type 和 base.Payload 设为按钮点击标准事件的副本，其余字段保留。
func ButtonClicked(base message.Event, payload message.ButtonClickedPayload) *message.Event {
	base.Type = event.ButtonClickedName
	base.Payload = &payload
	return &base
}
