package event

import "github.com/AlonaBot/AlonaBot/sdk/message"

// MessageFilter tells Core which message events to deliver to a route. Core
// accepts it for [MessageCreated], [MessageEdited] and [MessageDeleted].
//
// ToMe matches the original new-message flag, before BeforeEvent hooks. ChatTypes
// matches the chat type of any of the three events. Wake words match text in the
// created or edited payload after BeforeEvent hooks. Deletions have no text to match.
// With no TriggersConfig, any enabled condition can match.
//
// TriggersConfig selects conditions from the chat's effective configuration.
// "mention" matches an addressed new message in a group, "private" matches a
// private chat, and "wake_word" enables the configured word list.
type MessageFilter struct {
	ToMe            bool               // Matches the original ToMe flag of a new message.
	ChatTypes       []message.ChatType // Matches any listed private, group or channel chat type.
	WakeWordsConfig string             // Dotted path to a string-list configuration field.
	TriggersConfig  string             // Dotted path to the trigger multi-select. Replaces ToMe and ChatTypes and requires WakeWordsConfig.
}
