package event

import (
	"encoding/json"
	"fmt"
	"reflect"

	"github.com/AlonaBot/AlonaBot/sdk/internal/convert"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

// Declaration describes the extension event registered by an adapter.
type Declaration = convert.EventDeclaration

// Definition binds an adapter event name and version to its Go payload type.
type Definition[T any] struct{ rewriteEvent[*T] }

// Event declares an adapter event with a struct payload T. Callbacks receive *T.
//
// Share the same declaration between the adapter that emits the event and the plugin that subscribes.
//
//	receipt := event.Event[Receipt]("shop.receipt", 1)
//	p.On(receipt).Handle(func(c *sdk.EventContext, e *Receipt) error {
//		return c.Reply(fmt.Sprintf("Receipt has %d entries.", e.Count))
//	})
//
// Registration requires a valid event name, a nonzero version, and a struct payload.
func Event[T any](name string, version uint32) Definition[T] {
	return Definition[T]{rewriteEvent[*T]{conversation[*T]{definition{name: name, payload: reflect.TypeFor[*T](), version: version, adapter: true}}}}
}

// Declaration builds the event declaration used by the adapter registry.
//
//	declaration := receipt.Declaration()
func (d Definition[T]) Declaration() Declaration {
	return convert.DeclareEvent[T](d.name, d.version)
}

// New returns a copy of base with the declared event name and encoded payload.
//
//	incoming, err := receipt.New(base, Receipt{Count: 1})
//
// An encoding failure returns the original error with the event name.
func (d Definition[T]) New(base message.Event, payload T) (*message.Event, error) {
	// 1. Encode the typed payload before changing the event copy.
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
// It returns an error if incoming has the wrong event name, version, or JSON payload.
func (d Definition[T]) Decode(event *message.Event) (T, error) {
	// 1. Verify that the event identity and envelope match the declaration.
	var value T
	if event == nil || event.Type != d.name {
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
