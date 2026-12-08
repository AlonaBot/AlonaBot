package adapter

import (
	"github.com/AlonaBot/AlonaBot/sdk/event"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

// MessageCreated builds the standard event for a new message.
//
//	ev := adapter.MessageCreated(base, message.CreatedPayload{
//		PlatformMessageID: "42", Chain: message.Chain{message.Text("Hello")},
//	})
//
// It replaces Type and Payload in a shallow copy of base. Set the instance and
// chat fields required by [Core.Deliver]. Use [message.SID] for Session, and set
// Actor.AdapterInstanceID to the same instance as base.AdapterInstanceID when
// including a sender.
func MessageCreated(base message.Event, payload message.CreatedPayload) *message.Event {
	base.Type = event.MessageCreatedName
	base.Payload = &payload
	return &base
}

// MessageEdited builds the standard event for a message edit.
//
//	ev := adapter.MessageEdited(base, message.EditedPayload{PlatformMessageID: "42", Chain: message.Chain{message.Text("Updated")}})
//
// It replaces Type and Payload in a shallow copy of base. Set the instance and
// chat fields required by [Core.Deliver].
func MessageEdited(base message.Event, payload message.EditedPayload) *message.Event {
	base.Type = event.MessageEditedName
	base.Payload = &payload
	return &base
}

// MessageDeleted builds the standard event for a message deletion.
//
//	ev := adapter.MessageDeleted(base, message.DeletedPayload{PlatformMessageIDs: []string{"42"}})
//
// It replaces Type and Payload in a shallow copy of base. Set the instance and
// chat fields required by [Core.Deliver].
func MessageDeleted(base message.Event, payload message.DeletedPayload) *message.Event {
	base.Type = event.MessageDeletedName
	base.Payload = &payload
	return &base
}

// MemberJoined builds the standard event for a member joining a chat.
//
//	ev := adapter.MemberJoined(base, message.MemberPayload{MemberExternalUserID: "42"})
//
// It replaces Type and Payload in a shallow copy of base. Set the instance and
// chat fields required by [Core.Deliver].
func MemberJoined(base message.Event, payload message.MemberPayload) *message.Event {
	base.Type = event.MemberJoinedName
	base.Payload = &payload
	return &base
}

// MemberLeft builds the standard event for a member leaving a chat.
//
//	ev := adapter.MemberLeft(base, message.MemberPayload{MemberExternalUserID: "42"})
//
// It replaces Type and Payload in a shallow copy of base. Set the instance and
// chat fields required by [Core.Deliver].
func MemberLeft(base message.Event, payload message.MemberPayload) *message.Event {
	base.Type = event.MemberLeftName
	base.Payload = &payload
	return &base
}

// ReactionAdded builds the standard event for a reaction added to a message.
//
//	ev := adapter.ReactionAdded(base, message.ReactionAddedPayload{PlatformMessageID: "42", Reaction: "👍"})
//
// It replaces Type and Payload in a shallow copy of base. Set the instance and
// chat fields required by [Core.Deliver].
func ReactionAdded(base message.Event, payload message.ReactionAddedPayload) *message.Event {
	base.Type = event.ReactionAddedName
	base.Payload = &payload
	return &base
}

// ButtonClicked builds the standard event for a button click.
//
//	ev := adapter.ButtonClicked(base, message.ButtonClickedPayload{
//		Value: callbackData, CallbackID: callbackID, OriginPlatformMessageID: messageID,
//	})
//
// It replaces Type and Payload in a shallow copy of base. Set the instance,
// chat and clicking actor using the identity rules in [Core.Deliver]. Pass
// the platform's callback data as Value so Core can resolve the signed action.
func ButtonClicked(base message.Event, payload message.ButtonClickedPayload) *message.Event {
	base.Type = event.ButtonClickedName
	base.Payload = &payload
	return &base
}
