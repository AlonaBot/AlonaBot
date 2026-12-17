package event

import (
	"encoding/json"
	"fmt"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"reflect"

	"github.com/AlonaBot/AlonaBot/sdk/internal/convert"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

// Declaration describes the extension event registered by an adapter.
type Declaration = convert.EventDeclaration

// Definition describes a typed platform event that always belongs to a chat
// session. Plugins can subscribe or rewrite its payload in chat context.
type Definition[T any] struct {
	rewriteEvent[*T]
	extension[T]
}

// AccountDefinition describes a typed platform event that has no chat
// session. Account handlers do not receive a chat reply target.
type AccountDefinition[T any] struct {
	rewriteAccount[*T]
	extension[T]
}

type extension[T any] struct {
	name    string
	version uint32
	scope   pb.EventScope
}

// Chat declares a platform event tied to a session. Subscribe to it with On.
//
//	desc := event.Chat[Receipt]("shop.receipt", 1)
//	p.On(desc).Handle(func(c *sdk.EventContext, e *Receipt) error {
//		return c.Reply(fmt.Sprintf("Receipt has %d entries.", e.Count))
//	})
//
// T must be a struct and version must be nonzero. Use the same full name
// and version in the adapter declaration and plugin subscription. [Definition.New]
// requires a nonempty Session for chat events.
//
// See [Platform-specific events and segments].
//
// [Platform-specific events and segments]: https://alonabot.github.io/en/docs/develop/adapter#platform-specific-events-and-segments
func Chat[T any](name string, version uint32) Definition[T] {
	base := definition{name: name, payload: reflect.TypeFor[*T](), version: version, adapter: true}
	return Definition[T]{rewriteEvent[*T]{conversation[*T]{base}}, extension[T]{name, version, pb.EventScope_EVENT_SCOPE_CHAT}}
}

// Account declares a platform event with no session. Subscribe to it with OnAccount.
//
//	status := event.Account[LoginStatus]("shop.login_status", 1)
//
// T must be a struct and version must be nonzero. Use the same full name
// and version in the adapter declaration and plugin subscription. An account
// event must leave Session empty.
//
// See [Platform-specific events and segments].
//
// [Platform-specific events and segments]: https://alonabot.github.io/en/docs/develop/adapter#platform-specific-events-and-segments
func Account[T any](name string, version uint32) AccountDefinition[T] {
	base := definition{name: name, payload: reflect.TypeFor[*T](), version: version, adapter: true}
	return AccountDefinition[T]{rewriteAccount[*T]{accountEvent[*T]{base}}, extension[T]{name, version, pb.EventScope_EVENT_SCOPE_ACCOUNT}}
}

// Declaration builds the event declaration used by the adapter registry.
//
//	declaration := receipt.Declaration()
//
// The declaration retains the selected scope and the payload schema inferred
// from T. Register it on the adapter before emitting events of this type.
func (d extension[T]) Declaration() Declaration {
	return convert.DeclareEvent[T](d.name, d.version, d.scope)
}

// New returns a copy of base with the declared event name and encoded payload.
//
//	incoming, err := receipt.New(base, Receipt{Count: 1})
//
// For a chat event, base must name the conversation in Session. For an
// account event, leave Session empty. New makes a shallow copy of base and
// replaces Type and Payload. If Session does not match the definition, or
// if the payload cannot be encoded as JSON, the call returns no event.
// The caller still needs to deliver a successfully built event.
func (d extension[T]) New(base message.Event, payload T) (*message.Event, error) {
	// 1. Check the declared scope and encode before changing the event copy.
	if (d.scope == pb.EventScope_EVENT_SCOPE_CHAT) != (base.Session != "") {
		return nil, fmt.Errorf("adapter event %q does not match its declared scope", d.name)
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("encode adapter event %q: %w", d.name, err)
	}

	// 2. Bind the declaration to the copy while retaining its original source fields.
	base.Type = d.name
	base.Payload = &message.AdapterEventPayload{Version: d.version, PayloadJSON: string(raw)}
	return &base, nil
}

// Decode checks the event name and version before decoding its payload.
//
//	payload, err := receipt.Decode(incoming)
//
// Decode rejects nil events, mismatched scopes or names, and absent or
// mismatched versioned payloads. A JSON decoding error returns the partially
// decoded value and the error; do not use the value unless the error is nil.
func (d extension[T]) Decode(event *message.Event) (T, error) {
	// 1. Verify that the event identity and envelope match the declaration.
	var value T
	if event == nil || event.Type != d.name || (d.scope == pb.EventScope_EVENT_SCOPE_CHAT) != (event.Session != "") {
		return value, fmt.Errorf("adapter event does not match %q", d.name)
	}
	payload, ok := event.Payload.(*message.AdapterEventPayload)
	if !ok || payload == nil || payload.Version != d.version {
		return value, fmt.Errorf("adapter event %q payload version does not match %d", d.name, d.version)
	}

	// 2. Decode the validated envelope into the declared payload type.
	if err := json.Unmarshal([]byte(payload.PayloadJSON), &value); err != nil {
		return value, fmt.Errorf("decode adapter event %q: %w", d.name, err)
	}
	return value, nil
}
