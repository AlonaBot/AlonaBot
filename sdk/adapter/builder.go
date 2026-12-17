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

// Builder collects one platform's declarations and creates independent account instances.
type Builder[I Instance] struct {
	entryAccess
	registry *Registry[I]
	start    func(*Context) (I, error)
}

// New infers the platform's instance type from its start function.
//
//	platform := adapter.New(shop, Start).Use(Group, Media)
//
// Supply at most one metadata value for ordinary builds. Register modules before
// running the component. Merely importing a definition package starts no process.
func New[I Instance](platform Namespace, start func(*Context) (I, error), metadata ...component.Metadata) *Builder[I] {
	pc, _, _, _ := runtime.Caller(1)
	entry, _ := inproc.RuntimeFunctionParts(runtime.FuncForPC(pc).Name())
	r := NewRegistry[I](platform.AdapterID(), metadata...)
	if start == nil {
		r.metadataError = errors.Join(r.metadataError, errors.New("adapter start function is nil"))
	}
	return &Builder[I]{entryAccess: inproc.NewAccess[struct{}](entry), registry: r, start: start}
}

// Use runs modules in declaration order on this platform's registry.
//
//	platform.Use(Group, Friend, Media)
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

// Actions binds platform operations directly on a small adapter.
func (b *Builder[I]) Actions(bindings ...ActionBinding[I]) *Builder[I] {
	b.registry.Actions(bindings...)
	return b
}

// Messages registers extension formats directly without a separate module.
func (b *Builder[I]) Messages(bindings ...message.Registration) *Builder[I] {
	b.registry.Messages(bindings...)
	return b
}

// Events registers the event types this adapter can emit.
func (b *Builder[I]) Events(definitions ...EventDefinition) *Builder[I] {
	b.registry.Events(definitions...)
	return b
}

// Permissions declares platform permissions and their implications.
func (b *Builder[I]) Permissions(definitions ...PermissionDefinition) *Builder[I] {
	b.registry.Permissions(definitions...)
	return b
}

// Registry returns the declarations shared by all instances of this platform.
func (b *Builder[I]) Registry() *Registry[I] { return b.registry }

// Start verifies the configured account and starts one instance.
func (b *Builder[I]) Start(ctx *Context) (I, error) {
	if b.start == nil {
		var zero I
		return zero, errors.New("adapter start function is nil")
	}
	return b.start(ctx)
}

// Run connects the configured adapter to Core until shutdown.
//
//	return adapter.New(shop, Start).Use(Group, Media).Run()
func (b *Builder[I]) Run() error { return Run(b) }

// Run starts a standalone process for an adapter with its bound CLI resources.
//
//	if err := adapter.Run(telegram.New()); err != nil {
//	    log.Fatal(err)
//	}
//
// Missing resources, invalid declarations, startup failures and unexpected
// disconnects are returned to the caller. To run a single account independently
// of Core use NewBot instead.
func Run[I Instance](a Adapter[I]) error {
	binding, ok := componentresources.Standalone()
	if !ok {
		return fmt.Errorf("entry package %q has no registered resources; use alonabot build or alonabot run", inproc.AdapterEntry(a))
	}
	return inproc.Entrypoints[sdk.Plugin]().AdapterProcess(Bind(a), binding)
}
