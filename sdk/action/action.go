// Package action declares and calls versioned operations owned by one platform.
//
// Use [Chat] for operations that receive a conversation and [Account] for
// operations that only need an account. The definition and the typed
// function returned by Export refer to the same wire name and version.
// Importing them does not start an adapter or register a handler.
//
// # Action targets and errors
//
// A handler can supply its current target through [Caller]. To select a
// different one, bind an instance-qualified SID or account instance to a
// platform client. Background jobs can use [NewClient]. Core checks send
// permission for a conversation and instance access for an account; a
// declaration or a previous discovery result never grants access.
//
// Core returns PERMISSION_DENIED for denied access, UNSUPPORTED for an
// unavailable action version and INVALID_ARGUMENT for a mismatched scope
// or parameters outside the declared schema. A platform error need not
// discard the response. Use [Definition.CallRaw] when the distinction
// between a missing body and a valid zero value matters.
//
// See [Declare and discover an action].
//
// [Declare and discover an action]: https://alonabot.github.io/en/docs/develop/adapter-extensions#declare-and-discover-an-action
package action

import (
	"context"
	"encoding/json"

	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
)

// Caller executes an adapter action and returns its raw JSON result.
// Callback contexts such as *sdk.CommandContext, a bound *sdk.AdapterClient and
// a background [Client] satisfy Caller.
type Caller interface{ registry.ActionCaller }

type actionCall = registry.ActionCall

// Client calls actions independently of any handler. It keeps the cancellation and deadline of its creation context and uses the active Session for each call.
type Client struct{ actionCall }

var _ Caller = (*Client)(nil)

// NewClient creates a background action client.
//
//	client := action.NewClient(ctx)
//
// Pass a context from an active component, such as the context passed to OnActivated. The client uses it for each action's cancellation and deadline.
func NewClient(ctx context.Context) *Client {
	return &Client{func(to, name string, version uint32, params any) (json.RawMessage, error) {
		return registry.CallAction(ctx, nil, to, name, version, params, "")
	}}
}
