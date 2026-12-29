package message

import (
	"time"

	"github.com/AlonaBot/AlonaBot/contracts/adapterops"
	contractmessage "github.com/AlonaBot/AlonaBot/contracts/message"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
)

// Actor identifies the event's sender and carries the permissions Core assigned.
type Actor struct {
	ExternalUserID, AdapterInstanceID, DisplayName, Locale string
	Permissions                                            []string
}

// Capability describes a versioned platform feature and whether the adapter supports it.
type Capability struct {
	Name      string
	Version   uint32
	Supported bool
	TextLimit *TextLimit // Nil when no text limit is declared.
}

// SendCapability is the [Capability.Name] for message sending.
const SendCapability = adapterops.SendCapability

// TextUnit selects how an adapter counts text for a limit.
type TextUnit int

const (
	TextUTF16CodeUnits    TextUnit = iota + 1 // TextUTF16CodeUnits counts UTF-16 code units.
	TextUnicodeCodePoints                     // TextUnicodeCodePoints counts Unicode code points.
	TextBytes                                 // TextBytes counts UTF-8 bytes.
)

// TextLimit specifies a positive maximum for one piece of text and the unit used to count it.
type TextLimit struct {
	Max  uint64   `json:"max"`
	Unit TextUnit `json:"unit"` // Required when declaring a limit.
}

// EventSource identifies where an event originated.
type EventSource int

const (
	SourceAdapter   EventSource = iota + 1 // SourceAdapter identifies an event from a platform adapter.
	SourceScheduler                        // SourceScheduler identifies an event from the scheduler.
)

// ChatType identifies the kind of chat associated with an event.
type ChatType int

const (
	ChatUnspecified ChatType = iota // ChatUnspecified indicates that no chat type was supplied.
	ChatPrivate                     // ChatPrivate identifies a direct chat.
	ChatGroup                       // ChatGroup identifies a group chat.
	ChatChannel                     // A Telegram broadcast channel or a QQ channel chat with multiple participants.
)

// PlatformMessage contains the platform message attached to an event.
type PlatformMessage struct {
	PlatformMessageID string
	Chain             Chain
	MediaGroupID      string // Album identifier supplied only by Telegram among the official adapters. Empty when absent.
}

// Payload is the closed set of standard and adapter extension event payloads.
type Payload interface{ payload() }

// Event contains an inbound event. The SDK gives each handler its own copy of
// the protocol event. When constructing an event, use a nil Payload interface
// for an absent payload or a non-nil pointer to a concrete payload.
type Event struct {
	ID, Type                                string
	Source                                  EventSource
	OccurredAt                              time.Time
	AdapterID, AdapterInstanceID, AccountID string
	Session                                 string
	ChatType                                ChatType
	ChatTitle                               string // Platform display name of the chat, if supplied.
	Actor                                   *Actor
	Message                                 *PlatformMessage
	Payload                                 Payload
	Capabilities                            []Capability
	PlatformPayload                         []byte
	SourceEventID                           string
}

// Ref returns the reference for a new message, edited message, reaction or
// button's origin. It returns an empty string when the event has no supported
// message ID or SID.
func (e *Event) Ref() string {
	var id string
	switch p := e.Payload.(type) {
	case *CreatedPayload:
		id = p.PlatformMessageID
	case *EditedPayload:
		id = p.PlatformMessageID
	case *ReactionAddedPayload:
		id = p.PlatformMessageID
	case *ButtonClickedPayload:
		id = p.OriginPlatformMessageID
	}

	if id == "" || e.Session == "" {
		return ""
	}
	return Ref(e.Session, id)
}

// CreatedPayload contains a new message and whether it was addressed to the bot.
type CreatedPayload struct {
	PlatformMessageID string
	Chain             Chain
	ToMe              bool
}

// EditedPayload contains the edited message. Telegram supports this event.
// It carries only the new content; a plugin that compares edits keeps the
// original itself.
type EditedPayload struct {
	PlatformMessageID string
	Chain             Chain
}

// DeletedPayload lists the deleted message IDs. OneBot 11 supports this event.
type DeletedPayload struct{ PlatformMessageIDs []string }

// ButtonClickedPayload carries a button click and its platform callback ID.
// The adapter supplies Value as the platform callback data. Core resolves that
// data and gives the plugin the registered action, schema version and JSON value.
type ButtonClickedPayload struct {
	ActionID                                   string
	ActionSchemaVersion                        uint32
	Value, CallbackID, OriginPlatformMessageID string
}

// MemberPayload identifies the member who joined or left. Telegram and OneBot 11 support these events.
type MemberPayload struct{ MemberExternalUserID string }

// ReactionAddedPayload identifies the message and its new reaction. Telegram supports this event.
type ReactionAddedPayload struct{ PlatformMessageID, Reaction string }

// CommandResult describes the outcome of a command invocation.
type CommandResult = contractmessage.CommandResult

const (
	// CommandOK reports a successful invocation.
	CommandOK CommandResult = contractmessage.CommandOK
	// CommandError reports a failed invocation.
	CommandError CommandResult = contractmessage.CommandError
	// CommandDenied reports an invocation denied by policy.
	CommandDenied CommandResult = contractmessage.CommandDenied
)

// CommandInvokedPayload identifies a command invocation and its outcome without exposing arguments or chat content.
type CommandInvokedPayload struct {
	PluginID, RouteID, CommandName string
	Result                         CommandResult
	DurationMS                     uint64 // Handler runtime in milliseconds. Zero for a denied invocation.
}

// ScheduledPayload identifies a task run and its scheduled time.
type ScheduledPayload struct {
	JobID, RunID string
	ScheduledAt  time.Time // Original due time for an overdue one-time task.
	TaskKey      string    // Dynamic task key. Empty for a static job.
}

// BotOnlinePayload identifies an adapter account that came online.
type BotOnlinePayload struct{ AdapterID, AdapterInstanceID, AccountID, AccountDisplayName string }

// CommandMenuReadyPayload signals that the plugin can take over a manual command menu.
// ChatID uses type:chatID and is empty for account-level notifications.
type CommandMenuReadyPayload struct{ AdapterID, AdapterInstanceID, AccountID, ChatID string }

// payload marks CommandMenuReadyPayload as a supported event payload.
func (*CommandMenuReadyPayload) payload() {}

// OfflineReason identifies why an adapter instance went offline.
type OfflineReason int

const (
	OfflineStopped        OfflineReason = iota + 1 // OfflineStopped indicates an intentional stop.
	OfflineAdapterExited                           // OfflineAdapterExited indicates that the adapter process exited.
	OfflineInstanceFailed                          // OfflineInstanceFailed indicates that the instance reported a fatal failure.
)

// BotOfflinePayload identifies an account that went offline, its reason and any safe error.
type BotOfflinePayload struct {
	AdapterID, AdapterInstanceID, AccountID string
	Reason                                  OfflineReason
	SafeError                               *errcode.Error
}

// AdapterEventPayload carries the version and original JSON of a platform extension event.
type AdapterEventPayload struct {
	Version     uint32
	PayloadJSON string
}

// payload marks CreatedPayload as a supported event payload.
func (*CreatedPayload) payload() {}

// payload marks EditedPayload as a supported event payload.
func (*EditedPayload) payload() {}

// payload marks DeletedPayload as a supported event payload.
func (*DeletedPayload) payload() {}

// payload marks ButtonClickedPayload as a supported event payload.
func (*ButtonClickedPayload) payload() {}

// payload marks MemberPayload as a supported event payload.
func (*MemberPayload) payload() {}

// payload marks ReactionAddedPayload as a supported event payload.
func (*ReactionAddedPayload) payload() {}

// payload marks CommandInvokedPayload as a supported event payload.
func (*CommandInvokedPayload) payload() {}

// payload marks ScheduledPayload as a supported event payload.
func (*ScheduledPayload) payload() {}

// payload marks BotOnlinePayload as a supported event payload.
func (*BotOnlinePayload) payload() {}

// payload marks BotOfflinePayload as a supported event payload.
func (*BotOfflinePayload) payload() {}

// payload marks AdapterEventPayload as a supported event payload.
func (*AdapterEventPayload) payload() {}
