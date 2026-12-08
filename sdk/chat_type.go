package sdk

import "github.com/AlonaBot/AlonaBot/sdk/message"

// ChatType uses the SID when the target identifies a chat, then the event's type
// or the type inherited from the caller when there is no event.
func (c *invocation) ChatType() message.ChatType {
	if target := c.target(); target.GetChatId() != "" {
		_, chatType, _, _, _ := message.ParseSID(c.Session())
		return chatType
	}
	if c.event != nil {
		return message.ChatType(c.event.GetChatType())
	}
	return message.ChatType(c.chatType)
}

// IsPrivate reports whether the trusted chat type is private.
func (c *invocation) IsPrivate() bool { return c.ChatType() == message.ChatPrivate }

// IsGroup reports whether the trusted chat type is group.
func (c *invocation) IsGroup() bool { return c.ChatType() == message.ChatGroup }
