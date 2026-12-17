// Package adapteremit binds platform events to a running adapter's identity
// and carries optional receive checkpoints. [Bind] validates identity for
// both adapter runtimes. [WithCursor] preserves whether an update replaces
// the saved position or leaves it unchanged.
package adapteremit

import (
	"fmt"
	"slices"

	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

// Option supplies the cursor for a platform update without changing its events.
type Option struct{ cursor []byte }

// WithCursor copies the supplied cursor. A nil input becomes an explicitly
// empty cursor, which clears the saved position rather than preserving it.
func WithCursor(cursor []byte) Option {
	return Option{cursor: append([]byte{}, cursor...)}
}

// Cursor returns an independent copy of the supplied cursor, or nil when omitted.
func (o Option) Cursor() []byte { return slices.Clone(o.cursor) }

// Cursor returns the last supplied cursor, or nil to preserve the stored cursor.
func Cursor(options []Option) []byte {
	var cursor []byte
	for _, option := range options {
		if option.cursor != nil {
			cursor = option.cursor
		}
	}
	return cursor
}

// EventError labels a batch failure with its zero-based input index while
// keeping the original error available to errors.Is and errors.As.
func EventError(index int, err error) error {
	return fmt.Errorf("event %d: %w", index, err)
}

// Bind returns an event attributed to the supplied adapter, instance, and
// account. It rejects a nil event, contradictory identity, or invalid chat
// scope. It copies Actor before changing it; other nested data remains shared.
// Bind does not validate the event payload or authorize actor permissions.
func Bind(event *message.Event, adapterID, instanceID, accountID string) (message.Event, error) {
	// 1. Fill identity from the emitting instance; reject conflicting claims.
	if event == nil {
		return message.Event{}, errcode.InvalidArgument.New("adapter event is nil")
	}
	result := *event
	if result.AdapterID != "" && result.AdapterID != adapterID ||
		result.AdapterInstanceID != "" && result.AdapterInstanceID != instanceID ||
		result.AccountID != "" && result.AccountID != accountID {
		return message.Event{}, errcode.InvalidArgument.New("event identity does not match the adapter instance")
	}
	result.AdapterID, result.AdapterInstanceID, result.AccountID = adapterID, instanceID, accountID
	if result.Actor != nil {
		actor := *result.Actor
		if actor.AdapterInstanceID != "" && actor.AdapterInstanceID != instanceID {
			return message.Event{}, errcode.InvalidArgument.New("event actor does not match the adapter instance")
		}
		actor.AdapterInstanceID = instanceID
		result.Actor = &actor
	}

	// 2. Normalize a chat SID to that instance, or require empty chat fields
	// when the event is scoped to the account.
	if result.Session != "" {
		id, chatType, chatID, threadID, err := message.ParseSID(result.Session)
		if err != nil {
			return message.Event{}, err
		}
		if id != instanceID || result.ChatType != message.ChatUnspecified && result.ChatType != chatType {
			return message.Event{}, errcode.InvalidArgument.New("event session does not match the adapter instance or chat type")
		}
		result.ChatType = chatType
		result.Session = message.SID(id, chatType, chatID, threadID)
	} else if result.ChatType != message.ChatUnspecified || result.ChatTitle != "" {
		return message.Event{}, errcode.InvalidArgument.New("event chat type and title require a session")
	}
	return result, nil
}
