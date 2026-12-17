// Package adapter defines platform integration interfaces for adapters and standalone bots.
//
// [Adapter] creates account instances, [Registry] freezes declarations and dispatch,
// and [PlatformFileReader] provides optional access to platform files.
// [Editor] supports optional message editing, [CommandSynchronizer] synchronizes command menus,
// and [Registry.WithCheck] registers read-only checks for message combinations.
// [Core] delivers events and cursors to the host and reads outbound media.
// Instance configuration is supplied at startup. Run connects to a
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

// StartRequest supplies a host's account settings and opaque receive cursor.
type StartRequest = adapterhost.StartRequest

// Core delivers events, persists cursors and reads leased media until Stop.
type Core = adapterhost.Core

// PlatformFileReader optionally reads a platform file in chunks.
type PlatformFileReader = adapterhost.PlatformFileReader

// Instance identifies an account and owns its receive and shutdown lifecycle.
type Instance = adapterhost.Instance

// NodesReader expands an inbound forward or reference in the same chat.
type NodesReader = adapterhost.NodesReader

// Adapter exposes the platform registry and starts account instances of type I.
type Adapter[I Instance] interface {
	Registry() *Registry[I]
	// Start verifies the configured account and starts receiving. The Core client belongs to the instance and is valid until shutdown.
	Start(ctx *Context) (I, error)
}

// HTTPRegistrar declares HTTP routes and pages for the adapter Session.
// The SDK calls it once per start and freezes the registrar when the callback returns.
type HTTPRegistrar interface {
	// RegisterHTTP registers routes synchronously for this Session.
	RegisterHTTP(web.Registrar)
}
