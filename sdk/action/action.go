// Package action calls platform actions declared by adapters. Use a
// [Definition] for typed parameters and results, and a [Client] for
// background calls.
//
// # Action targets and errors
//
// Pass an instance-qualified SID for a chat action or an adapter instance name
// for an account action. Core checks send permission for a chat action and
// instance access for an account action.
//
// Core returns PERMISSION_DENIED when access is denied, UNSUPPORTED when the
// selected instance does not support the named action and version, and
// INVALID_ARGUMENT for invalid parameters, including a mismatch with the
// declared JSON schema, or a target that does not fit the declared scope.
// See [Client.CallAction] and [Definition.Call] for empty targets.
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
