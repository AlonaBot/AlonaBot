package format

import (
	"context"
	"reflect"

	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/internal/convert"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

// Registration supplies the declaration the adapter registry uses to validate
// an extension. Create one with [Definition.Directions], [Definition.Handle],
// or a [CodecBinding] rather than implementing the interface directly.
type Registration interface {
	MessageRegistration() (convert.FormatBinding, error)
	isMessageRegistration()
}

// registrationBinding is a frozen definition with explicitly selected message directions.
type registrationBinding struct {
	binding convert.FormatBinding
	err     error
}

// isMessageRegistration restricts registrations to SDK-produced bindings.
func (b registrationBinding) isMessageRegistration() {}

// MessageRegistration exposes the frozen registration to the adapter SDK.
func (b registrationBinding) MessageRegistration() (convert.FormatBinding, error) {
	return b.binding, b.err
}

// Directions declares whether an existing whole-chain implementation can receive, send or do both.
//
//	registry.Messages(face.Directions(true, true))
//
// inbound and outbound are independent. A format declared only inbound is
// not sendable. Both false describe no supported direction and are rejected
// when the adapter freezes its registry. Use [Definition.Handle] to bind a
// standalone sender or a [CodecBinding] to infer directions from a codec.
//
// See [Platform-specific events and segments].
//
// [Platform-specific events and segments]: https://alonabot.github.io/en/docs/develop/adapter-extensions#platform-specific-events-and-segments
func (d Definition[T]) Directions(inbound, outbound bool) registrationBinding {
	format, err := d.Descriptor()
	return registrationBinding{binding: convert.FormatBinding{Format: format, Inbound: inbound, Outbound: outbound}, err: err}
}

// Handle binds a format to a standalone typed sender.
//
//	registry.Messages(receipt.Handle((*ShopInstance).SendReceipt))
//
// sender receives the instance, cancellation context, authorized chat SID,
// and decoded payload T. Handle declares only outbound support. A nil sender
// fails registration with [errcode.InvalidArgument]; the registry also
// verifies that its instance type can supply the receiver I. An invalid
// payload fails before sender is called.
//
// See [Declare message formats].
//
// [Declare message formats]: https://alonabot.github.io/en/docs/develop/adapter-messaging#declare-message-formats
func (d Definition[T]) Handle[I any](sender func(I, context.Context, string, T) (*message.SendResult, *errcode.Error)) registrationBinding {
	binding := d.Directions(false, true)
	binding.binding.InstanceType = reflect.TypeFor[I]()
	if sender == nil {
		binding.err = errcode.InvalidArgument.Errorf("extension %q has a nil sender", d.key.Name)
		return binding
	}
	binding.binding.Prepare = func(segment message.Segment) (func(any, context.Context, string) (*message.SendResult, *errcode.Error), *errcode.Error) {
		payload, err := d.Decode(segment)
		if err != nil {
			return nil, errcode.InvalidArgument.New(err.Error())
		}
		return func(instance any, ctx context.Context, to string) (*message.SendResult, *errcode.Error) {
			return sender(instance.(I), ctx, to, payload)
		}, nil
	}
	return binding
}
