// Package adapter defines platform integration interfaces for adapters and standalone bots.
//
// [New] builds an [Adapter] from a namespace and an account start function.
// [Registry] freezes declarations and dispatch for one Session,
// and [PlatformFileReader] provides optional access to platform files.
// [Editor] supports optional message editing, menu.Synchronizer synchronizes command menus,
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

// StartRequest carries one account's settings and saved receive cursor.
// Managed adapters receive [Context] in Start. Call [Context.Config] to
// read the fields declared in the account schema.
//
// When constructing StartRequest in a custom host, supply ConfigJSON and
// Config separately. Writing ConfigJSON does not update Config.
type StartRequest = adapterhost.StartRequest

// Core provides the account's event, cursor and media services.
// EmitBatch returns one flag per event in order. In managed mode, a false
// flag means that event did not enter the queue. Core does not roll the cursor
// back. Stop all receivers before returning from [Instance.Stop].
type Core = adapterhost.Core

// PlatformFileReader optionally reads a platform file in chunks. ReadPlatformFile
// returns next equal to offset + uint64(len(data)), including the final chunk.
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
	//
	// Return errcode.Unavailable when the platform cannot be reached. Core
	// shows the account as reconnecting and calls Start again until it
	// succeeds. A start that misses its deadline is retried the same way.
	// Any other error marks the account as failed.
	Start(ctx *Context) (I, error)
}

// HTTPRegistrar declares HTTP routes and pages for the adapter Session.
// The SDK calls it once per start and freezes the registrar when the callback returns.
type HTTPRegistrar interface {
	// RegisterHTTP registers routes synchronously for this Session.
	RegisterHTTP(web.Registrar)
}
