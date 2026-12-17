// Package adapter defines platform integration interfaces for adapters and standalone bots.
//
// [New] builds an [Adapter] from a namespace and an account start function.
// [Registry] freezes declarations and dispatch for one Session,
// and [PlatformFileReader] provides optional access to platform files.
// [Editor] supports optional message editing, [CommandSynchronizer] synchronizes command menus,
// and [Registry.WithCheck] registers read-only checks for message combinations.
// [Core] delivers events and cursors to the host and reads outbound media.
// [Context] carries each account's startup configuration. [Run] connects to a
// Core Session and [NewBot] runs an account directly in the host process.
// [HTTPRegistrar] declares component HTTP routes for either mode.
//
// See [Adapter and Instance interfaces].
//
// [Adapter and Instance interfaces]: https://alonabot.github.io/en/docs/develop/adapter#adapter-and-instance-interfaces
package adapter

import (
	"github.com/AlonaBot/AlonaBot/sdk/internal/adapterhost"
	"github.com/AlonaBot/AlonaBot/sdk/web"
)

// Account contains the identity verified by the platform.
type Account = adapterhost.Account

// StartRequest supplies one account's prepared settings and opaque receive
// cursor to the host. Adapter implementations normally receive [Context]
// rather than assembling a request themselves. Call [Context.Config] to bind
// declared settings; custom hosts that construct StartRequest provide the
// raw bytes and schema-backed snapshot independently.
type StartRequest = adapterhost.StartRequest

// Core provides the account's event, cursor and media services.
// EmitBatch returns one admission flag per event in order. When a managed
// call succeeds, a false flag does not roll back its cursor. Stop receiver
// goroutines before returning from [Instance.Stop].
type Core = adapterhost.Core

// PlatformFileReader optionally reads a platform file in chunks.
type PlatformFileReader = adapterhost.PlatformFileReader

// Instance identifies an account and owns its receive and shutdown lifecycle.
type Instance = adapterhost.Instance

// NodesReader expands an inbound forward or reference in the same chat.
type NodesReader = adapterhost.NodesReader

// Adapter shares one registry across a platform's accounts and creates
// a separate instance for each successful start. The host freezes the
// registry before starting accounts; changing it cannot retarget an active
// session. [New] supplies both methods for ordinary adapters.
type Adapter[I Instance] interface {
	// Registry supplies the declarations and handlers used by the next Session.
	Registry() *Registry[I]
	// Start verifies one account before returning its live instance. The
	// startup deadline belongs to this call, not the receiver's lifetime.
	// On failure, release any resources acquired before returning the error.
	Start(ctx *Context) (I, error)
}

// HTTPRegistrar declares HTTP routes and pages for the adapter Session.
// The SDK calls it once per start and freezes the registrar when the callback returns.
type HTTPRegistrar interface {
	// RegisterHTTP registers routes synchronously for this Session.
	RegisterHTTP(web.Registrar)
}
