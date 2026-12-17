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
// [Declare and discover an action]: https://alonabot.github.io/en/docs/develop/adapter#declare-and-discover-an-action
package action

import (
	"context"
	"encoding/json"

	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
)

// Caller executes an adapter action and returns its raw JSON result.
// Callback contexts such as *sdk.CommandContext, a bound *sdk.AdapterClient and
// a background [Client] satisfy Caller.
type Caller interface {
	CallAction(to string, name string, version uint32, params any) (json.RawMessage, error)
}

// Client calls actions independently of any handler. It keeps the cancellation and deadline of its creation context and uses the active Session for each call.
type Client struct {
	ctx context.Context
}

var _ Caller = (*Client)(nil)

// NewClient creates a background action client.
//
//	client := action.NewClient(ctx)
//
// Pass a context from an active component, such as the context passed to OnActivated. The client uses it for each action's cancellation and deadline.
func NewClient(ctx context.Context) *Client { return &Client{ctx: ctx} }

// CallAction executes a platform action independently and preserves partial results.
//
//	body, err := client.CallAction(session, "shop.restrict", 1, map[string]string{"user_id": "42"})
//
// An empty to selects the adapter's default instance for an account action.
// Without a configured default, Core returns FAILED_PRECONDITION. A background
// chat action needs an explicit SID. See Action targets and errors in the
// package documentation.
//
// Check the error even when JSON is present. A call that supplies neither
// JSON nor a call error returns a nil result and INTERNAL.
func (c *Client) CallAction(to string, name string, version uint32, params any) (json.RawMessage, error) {
	return registry.Action(c.ctx, to, name, version, params)
}
