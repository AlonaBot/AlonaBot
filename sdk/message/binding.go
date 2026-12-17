package message

import (
	"context"
	"reflect"

	"github.com/AlonaBot/AlonaBot/sdk/errcode"
)

// Registration supplies the declaration the adapter registry uses to validate
// an extension. Create one with [Definition.Directions], [Definition.Handle],
// or a [CodecBinding] rather than implementing the interface directly.
type Registration interface {
	MessageRegistration() (FormatBinding, error)
	isMessageRegistration()
}

// FormatBinding carries the erased registry metadata and optional standalone sender.
type FormatBinding struct {
	Format       MessageFormat
	Inbound      bool         // Accept this format in incoming chains.
	Outbound     bool         // Allow this format in outgoing chains.
	InstanceType reflect.Type // Nil when the registry does not bind a standalone receiver.
	// Prepare decodes a validated extension into a send operation without sending it.
	// A nil callback leaves outgoing conversion to the plan or whole-chain sender.
	Prepare func(Segment) (func(any, context.Context, string) (*SendResult, *errcode.Error), *errcode.Error)
}

// FormatRegistration is a frozen definition with explicitly selected message directions.
type FormatRegistration struct {
	binding FormatBinding
	err     error
}

// isMessageRegistration restricts registrations to SDK-produced bindings.
func (b FormatRegistration) isMessageRegistration() {}

// MessageRegistration exposes the frozen registration to the adapter SDK.
func (b FormatRegistration) MessageRegistration() (FormatBinding, error) {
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
// [Platform-specific events and segments]: https://alonabot.github.io/en/docs/develop/adapter#platform-specific-events-and-segments
func (d Definition[T]) Directions(inbound, outbound bool) FormatRegistration {
	format, err := d.Descriptor()
	return FormatRegistration{binding: FormatBinding{Format: format, Inbound: inbound, Outbound: outbound}, err: err}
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
// [Declare message formats]: https://alonabot.github.io/en/docs/develop/adapter#declare-message-formats
func (d Definition[T]) Handle[I any](sender func(I, context.Context, string, T) (*SendResult, *errcode.Error)) FormatRegistration {
	binding := d.Directions(false, true)
	binding.binding.InstanceType = reflect.TypeFor[I]()
	if sender == nil {
		binding.err = errcode.InvalidArgument.Errorf("extension %q has a nil sender", d.key.Name)
		return binding
	}
	binding.binding.Prepare = func(segment Segment) (func(any, context.Context, string) (*SendResult, *errcode.Error), *errcode.Error) {
		payload, err := d.Decode(segment)
		if err != nil {
			return nil, errcode.InvalidArgument.New(err.Error())
		}
		return func(instance any, ctx context.Context, to string) (*SendResult, *errcode.Error) {
			return sender(instance.(I), ctx, to, payload)
		}, nil
	}
	return binding
}
