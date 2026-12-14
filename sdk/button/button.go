// Package button declares typed actions for signed callback buttons.
//
// Use [Button] to choose a name and value type. Register the action with the
// plugin's OnButton method and call [Action.Button] to create a button that
// passes the value to that handler.
//
// See [Buttons].
//
// [Buttons]: https://alonabot.github.io/en/docs/advanced/buttons
package button

import (
	"encoding/json"
	"reflect"

	internaldecl "github.com/AlonaBot/AlonaBot/sdk/internal/declaration"
	"github.com/AlonaBot/AlonaBot/sdk/internal/messagecodec"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

// Action binds a signed button action to its Go value type.
type Action[T any] internaldecl.Button[T]

// Button declares an action whose value has type T.
//
// Build a button for an action that needs no additional value.
//
//	refresh := button.Button[struct{}]("refresh")
//	p.OnButton(refresh).Handle(func(c *sdk.ButtonContext, _ struct{}) error {
//		return c.Reply("Refreshed.")
//	})
//	choice := refresh.Button("Refresh", struct{}{})
//
// Carry a specific record revision in a typed callback value.
//
//	type ReviewSelection struct { Ticket string; Revision int }
//	review := button.Button[ReviewSelection]("review-revision")
//	p.OnButton(review).Handle(func(c *sdk.ButtonContext, selection ReviewSelection) error {
//		return c.Reply("Ticket " + selection.Ticket)
//	})
//	choice := review.Button("Review revision 7", ReviewSelection{Ticket: "42", Revision: 7})
//
// Registration requires a nonempty name and a nonzero schema version.
// Non-pointer types can supply the version through SchemaVersion(). Otherwise
// it is 1. Use the same declaration to build the button and register its
// click handler.
func Button[T any](name string) Action[T] {
	version := uint32(1)
	var value T
	if v, ok := any(value).(interface{ SchemaVersion() uint32 }); ok && reflect.TypeFor[T]().Kind() != reflect.Pointer {
		version = v.SchemaVersion()
	}
	return Action[T](internaldecl.NewButton[T](name, version))
}

// Button builds a callback button with the given label and JSON value.
//
//	acceptButton := accept.Button("Accept", "ticket-42")
//
// Use a nonempty label and a value that encodes to at most 1024 bytes of JSON.
// Register accept with the sending plugin's OnButton method. The SDK reports
// encoding errors when preparing the message. Core validates the button and
// issues the callback token during the send.
func (a Action[T]) Button(label string, value T) message.Button {
	encoded, err := json.Marshal(value)
	return messagecodec.NewButton(internaldecl.Button[T](a).Name(), label, string(encoded), err)
}
