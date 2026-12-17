package adapter

import (
	"time"

	"github.com/AlonaBot/AlonaBot/sdk/message"
)

// ChatEvent builds an event for one platform chat or topic.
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
// Use the platform chat ID, not the full SID. Add Thread for a topic.
// See https://alonabot.github.io/en/docs/develop/adapter.
func (c *Context) Chat(chatID string, chatType message.ChatType) ChatEvent {
	return ChatEvent{instanceID: c.InstanceID, chatID: chatID, base: message.Event{ChatType: chatType}}
}

// Thread sets the platform topic ID for the event; omit it for the main chat.
//
//	topic := instance.Chat(chatID, message.ChatGroup).Thread(topicID)
func (b ChatEvent) Thread(topicID string) ChatEvent {
	b.threadID = topicID
	return b
}

// Actor sets the platform user ID and display name.
//
//	fromUser := chat.Actor(userID, username)
func (b ChatEvent) Actor(userID, displayName string) ChatEvent {
	b.base.Actor = &message.Actor{ExternalUserID: userID, DisplayName: displayName}
	return b
}

// At sets the time the event occurred on the platform.
//
//	incoming := chat.At(receivedAt)
func (b ChatEvent) At(at time.Time) ChatEvent {
	b.base.OccurredAt = at
	return b
}

// Base returns the common event fields for a standard or extension event payload.
//
//	event, err := groupPoke.New(chat.Base(), payload)
func (b ChatEvent) Base() message.Event {
	base := b.base
	base.Session = message.SID(b.instanceID, base.ChatType, b.chatID, b.threadID)
	return base
}

// Message constructs a new-message event from the platform message ID and chain.
//
//	incoming := chat.Message(platformID, chain)
func (b ChatEvent) Message(platformID string, chain message.Chain) *message.Event {
	return MessageCreated(b.Base(), message.CreatedPayload{PlatformMessageID: platformID, Chain: chain})
}
