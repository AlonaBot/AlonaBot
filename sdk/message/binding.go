package message

import (
	"context"
	"reflect"

	"github.com/AlonaBot/AlonaBot/sdk/errcode"
)

// Registration describes an extension format and its supported directions.
type Registration interface {
	MessageRegistration() (FormatBinding, error)
	isMessageRegistration()
}

// FormatBinding carries the erased registry metadata and optional standalone sender.
type FormatBinding struct {
	Format       MessageFormat
	Inbound      bool
	Outbound     bool
	InstanceType reflect.Type
	Prepare      func(Segment) (func(any, context.Context, string) (*SendResult, *errcode.Error), *errcode.Error)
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
// Use Handle for a standalone sender or a codec binding when the SDK performs conversion.
func (d Definition[T]) Directions(inbound, outbound bool) FormatRegistration {
	format, err := d.Descriptor()
	return FormatRegistration{binding: FormatBinding{Format: format, Inbound: inbound, Outbound: outbound}, err: err}
}

// Handle binds a format to a standalone typed sender.
//
//	registry.Messages(receipt.Handle((*ShopInstance).SendReceipt))
//
// The payload and method result types are checked at compile time. Freeze
// verifies that the registered instance can supply the bound receiver.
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
