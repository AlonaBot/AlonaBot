package adapter

import (
	"time"

	"github.com/AlonaBot/AlonaBot/sdk/message"
)

// ChatEvent builds an event for one platform chat or topic. Builder methods
// return copies; retain the result of each call. Use [ChatEvent.Base] to
// construct an extension or [ChatEvent.Message] for a new message.
type ChatEvent struct {
	instanceID string
	chatID     string
	threadID   string
	base       message.Event
}

// Chat starts an event for the given platform chat.
//
//	event := instance.Chat(chatID, message.ChatGroup).Actor(userID, username).
//		At(receivedAt).Message(messageID, chain)
//
// chatID is the platform chat ID, not a SID. Use [ChatEvent.Thread] for a
// topic. Chat does not validate the identity or deliver an event; that occurs
// when it reaches [Core.Emit] or [Core.EmitBatch].
//
// See [Report events].
//
// [Report events]: https://alonabot.github.io/en/docs/develop/adapter#report-events-emit-and-emitbatch
func (c *Context) Chat(chatID string, chatType message.ChatType) ChatEvent {
	return ChatEvent{instanceID: c.InstanceID, chatID: chatID, base: message.Event{ChatType: chatType}}
}

// Thread sets the platform topic for the event. An empty topicID selects
// the main chat.
//
//	topic := instance.Chat(chatID, message.ChatGroup).Thread(topicID)
func (b ChatEvent) Thread(topicID string) ChatEvent {
	b.threadID = topicID
	return b
}

// Actor sets the platform user ID and display name.
//
//	fromUser := chat.Actor(userID, username)
//
// userID is the platform's external user ID. Calling Actor sets a new actor
// on the returned builder; omit the call entirely when the event has no actor.
func (b ChatEvent) Actor(userID, displayName string) ChatEvent {
	b.base.Actor = &message.Actor{ExternalUserID: userID, DisplayName: displayName}
	return b
}

// At sets the time the event occurred on the platform.
//
//	incoming := chat.At(receivedAt)
//
// A zero at leaves the occurrence time unspecified.
func (b ChatEvent) At(at time.Time) ChatEvent {
	b.base.OccurredAt = at
	return b
}

// Base returns the common event fields for a standard or extension event payload.
//
//	event, err := groupPoke.New(chat.Base(), payload)
//
// Base derives Session from the instance, chat, and optional topic. It does
// not set an event type, validate the identifiers, or clone nested fields.
func (b ChatEvent) Base() message.Event {
	base := b.base
	base.Session = message.SID(b.instanceID, base.ChatType, b.chatID, b.threadID)
	return base
}

// Message constructs a new-message event from the platform message ID and chain.
//
//	incoming := chat.Message(platformID, chain)
//
// platformID identifies the message within its platform chat, not a Core
// message reference. The chain is retained in the event; Message does not
// send it to the platform or dispatch it to plugins.
func (b ChatEvent) Message(platformID string, chain message.Chain) *message.Event {
	return MessageCreated(b.Base(), message.CreatedPayload{PlatformMessageID: platformID, Chain: chain})
}
