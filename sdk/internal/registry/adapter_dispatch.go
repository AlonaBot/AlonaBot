package registry

import (
	"context"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/internal/convert"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

// AdapterDispatch contains protocol callbacks bound to a frozen adapter registry.
type AdapterDispatch[I any] struct {
	freeze              func() (*convert.Descriptor, error)
	fixtureDeclarations func(any)
	supports            func(string) bool
	check               func(I, context.Context, *pb.Target, *pb.MessageChain) (message.SupportStatus, *errcode.Error)
	send                func(I, context.Context, *pb.Target, *pb.MessageChain) (*message.SendResult, *errcode.Error)
}

// NewAdapterDispatch connects the protocol entry points to the same registry binding.
func NewAdapterDispatch[I any](
	freeze func() (*convert.Descriptor, error),
	check func(I, context.Context, *pb.Target, *pb.MessageChain) (message.SupportStatus, *errcode.Error),
	send func(I, context.Context, *pb.Target, *pb.MessageChain) (*message.SendResult, *errcode.Error),
	supports func(string) bool,
	fixtureDeclarations func(any),
) AdapterDispatch[I] {
	return AdapterDispatch[I]{freeze: freeze, check: check, send: send, supports: supports, fixtureDeclarations: fixtureDeclarations}
}

// adapterDispatch exposes the bound callbacks to the SDK's internal dispatch functions.
func (d AdapterDispatch[I]) adapterDispatch() AdapterDispatch[I] { return d }

// AdapterDispatchSource exposes dispatch from a bound registry within the SDK.
type AdapterDispatchSource[I any] interface {
	adapterDispatch() AdapterDispatch[I]
}

// FreezeAdapter builds the declarations and dispatch tables for the same Session.
func FreezeAdapter[I any](source AdapterDispatchSource[I]) (*convert.Descriptor, error) {
	return source.adapterDispatch().freeze()
}

// AdapterSupportsOperation reports whether the instance method set supports rpc in this frozen Session.
func AdapterSupportsOperation[I any](source AdapterDispatchSource[I], rpc string) bool {
	return source.adapterDispatch().supports(rpc)
}

// CheckAdapterMessage preflights the chain using the original Session's frozen registry.
func CheckAdapterMessage[I any](source AdapterDispatchSource[I], instance I, ctx context.Context, target *pb.Target, chain *pb.MessageChain) (message.SupportStatus, *errcode.Error) {
	return source.adapterDispatch().check(instance, ctx, target, chain)
}

// SendAdapterMessage sends the chain using the original Session's frozen registry.
func SendAdapterMessage[I any](source AdapterDispatchSource[I], instance I, ctx context.Context, target *pb.Target, chain *pb.MessageChain) (*message.SendResult, *errcode.Error) {
	return source.adapterDispatch().send(instance, ctx, target, chain)
}

// SetAdapterFixtureDeclarations supplies static formats and extensions before an in-process fixture Session freezes.
func SetAdapterFixtureDeclarations[I any](source AdapterDispatchSource[I], declarations any) {
	source.adapterDispatch().fixtureDeclarations(declarations)
}
