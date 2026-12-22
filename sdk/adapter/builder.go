package adapter

import (
	"errors"
	"fmt"
	"runtime"

	"github.com/AlonaBot/AlonaBot/internal/componentresources"
	"github.com/AlonaBot/AlonaBot/internal/inproc"
	"github.com/AlonaBot/AlonaBot/sdk"
	"github.com/AlonaBot/AlonaBot/sdk/component"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

// entryAccess preserves the entry package for ordinary builds and CLI resource overlays.
type entryAccess = inproc.Access[struct{}]

// Builder owns the declarations and account factory for one platform.
// Registration methods update the same builder and return it, so calls can
// be chained. A Session copies the registrations when it starts. Adding a
// handler later does not change the actions that an active Session can call.
type Builder[I Instance] struct {
	entryAccess
	registry *Registry[I]
	start    func(*Context) (I, error)
}

// New constructs a platform and infers the instance type from start.
//
//	platform := adapter.New(shop, Start).Use(Group, Media)
//
// For a component with an explicit registry constructor:
//
//	func New() adapter.Adapter[*instance] {
//		return adapter.New(shop, Start).Use(Group, Media)
//	}
//
// Call New from the entry package so resource binding can identify it.
// Supply at most one metadata value for an ordinary build. The SDK reports
// a missing start function or an invalid registration before starting an
// account. Importing definitions alone does not start an account.
//
// See [Adapter and Instance interfaces].
//
// [Adapter and Instance interfaces]: https://alonabot.github.io/en/docs/develop/adapter#adapter-and-instance-interfaces
func New[I Instance](platform Namespace, start func(*Context) (I, error), metadata ...component.Metadata) *Builder[I] {
	// A generic builder's concrete type lives in the SDK. Bind resources to
	// the calling component instead of looking them up in the SDK package.
	pc, _, _, _ := runtime.Caller(1)
	entry, _ := inproc.RuntimeFunctionParts(runtime.FuncForPC(pc).Name())
	r := NewRegistry[I](platform.AdapterID(), metadata...)
	if start == nil {
		r.metadataError = errors.Join(r.metadataError, errors.New("adapter start function is nil"))
	}
	return &Builder[I]{entryAccess: inproc.NewAccess[struct{}](entry), registry: r, start: start}
}

// Use invokes each module synchronously against the shared registry.
//
//	platform.Use(Group, Media)
//
// Modules run in the order supplied. A nil module records an error but does
// not stop later modules. Startup can then report all registration errors.
//
// See [Adapter and Instance interfaces].
//
// [Adapter and Instance interfaces]: https://alonabot.github.io/en/docs/develop/adapter#adapter-and-instance-interfaces
func (b *Builder[I]) Use(modules ...func(*Registry[I])) *Builder[I] {
	for _, register := range modules {
		if register == nil {
			b.registry.mu.Lock()
			b.registry.metadataError = errors.Join(b.registry.metadataError, errors.New("adapter module is nil"))
			b.registry.mu.Unlock()
			continue
		}
		register(b.registry)
	}
	return b
}

// Actions registers instance-bound handlers without a separate module.
//
//	platform.Actions(inspect.Handle((*instance).inspect))
//
// Bindings must use this builder's instance type. The registry checks
// duplicate names and versions before starting the first account.
//
// See [Declare and discover an action].
//
// [Declare and discover an action]: https://alonabot.github.io/en/docs/develop/adapter-extensions#declare-and-discover-an-action
func (b *Builder[I]) Actions(bindings ...ActionBinding[I]) *Builder[I] {
	b.registry.Actions(bindings...)
	return b
}

// Messages declares extension formats and their supported directions.
//
//	platform.Messages(receipt.Directions(true, false))
//
// A receive-only format needs no sender. For a standalone sender, bind
// the method to the same instance type used by the builder.
//
// See [Declare message formats].
//
// [Declare message formats]: https://alonabot.github.io/en/docs/develop/adapter-messaging#declare-message-formats
func (b *Builder[I]) Messages(bindings ...message.Registration) *Builder[I] {
	b.registry.Messages(bindings...)
	return b
}

// Events registers the extension events this platform can emit.
//
//	platform.Events(event.Chat[Receipt]("shop.receipt", 1))
//
// Register at most one version for each qualified event name.
//
// See [Platform-specific events and segments].
//
// [Platform-specific events and segments]: https://alonabot.github.io/en/docs/develop/adapter-extensions#platform-specific-events-and-segments
func (b *Builder[I]) Events(definitions ...EventDefinition) *Builder[I] {
	b.registry.Events(definitions...)
	return b
}

// Permissions declares platform roles and the permissions they imply.
//
//	platform.Permissions(permission.Platform("shop.moderator").Implies(permission.ChatAdmin))
//
// Declaring a role does not assign it to a sender or change Agent policy.
//
// See [Platform permissions].
//
// [Platform permissions]: https://alonabot.github.io/en/docs/develop/adapter-extensions#platform-permissions
func (b *Builder[I]) Permissions(definitions ...PermissionDefinition) *Builder[I] {
	b.registry.Permissions(definitions...)
	return b
}

// Registry returns the declarations shared by all instances of this platform.
func (b *Builder[I]) Registry() *Registry[I] { return b.registry }

// Start invokes the supplied factory for one prepared account.
// The host owns ctx and its startup deadline. A missing factory returns
// the zero instance and an error; otherwise the factory's result and
// error are returned unchanged.
func (b *Builder[I]) Start(ctx *Context) (I, error) {
	if b.start == nil {
		var zero I
		return zero, errors.New("adapter start function is nil")
	}
	return b.start(ctx)
}

// Run serves this adapter on a Core Session until shutdown.
//
//	return adapter.New(shop, Start).Use(Group, Media).Run()
//
// This is the method form of [Run], with the same CLI resource and error
// requirements. It does not create a standalone in-process bot.
//
// See [Run].
//
// [Run]: https://alonabot.github.io/en/docs/develop/adapter#run
func (b *Builder[I]) Run() error { return Run(b) }

// Run serves a standalone adapter process using its bound CLI resources.
//
//	if err := adapter.Run(telegram.New()); err != nil {
//		log.Fatal(err)
//	}
//
// Missing resources, invalid declarations, startup failures and unexpected
// disconnects are returned to the caller. To run one account independently
// of a Core Session, use [NewBot] instead.
//
// See [Run].
//
// [Run]: https://alonabot.github.io/en/docs/develop/adapter#run
func Run[I Instance](a Adapter[I]) error {
	binding, ok := componentresources.Standalone()
	if !ok {
		return fmt.Errorf("entry package %q has no registered resources; use alonabot build or alonabot run", inproc.AdapterEntry(a))
	}
	return inproc.Entrypoints[sdk.Plugin]().AdapterProcess(Bind(a), binding)
}
