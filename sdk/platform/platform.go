// Package platform discovers and calls the selected adapter instance during a callback.
package platform

import (
	"encoding/json"

	"github.com/AlonaBot/AlonaBot/sdk/internal/platformclient"
)

// Client sends requests to one target while the handler is running.
// Use Adapter or AdapterFor to get a client. Do not copy it after first use.
// If you select a target by ID, [Client.Discover] fills in its platform and account.
type Client platformclient.State

// target shares the registration pinned by discovery with typed action calls.
func (a *Client) target() *platformclient.Target { return (*platformclient.State)(a).Target() }

// AdapterID returns the platform ID, which can be empty before discovery
// when the caller explicitly selected a target by SID or instance ID.
func (a *Client) AdapterID() string {
	if live := a.target().Discovered.Load(); live != nil {
		return live.Platform
	}
	return a.target().AdapterID
}

// InstanceID returns the configured instance ID.
func (a *Client) InstanceID() string { return a.target().InstanceID }

// AccountID returns the platform account ID, not the configured instance
// name. It can be empty until an explicitly selected target is resolved.
func (a *Client) AccountID() string {
	if live := a.target().Discovered.Load(); live != nil {
		return live.Account
	}
	return a.target().AccountID
}

// Session returns the default chat's SID, or an empty string for an account event.
func (a *Client) Session() string { return a.target().Session }

// Call invokes an action on the selected conversation or account.
//
//	body, err := client.Call("demo.inspect_chat", 1, params)
//
// For account-scoped operations, Core uses the selected conversation for
// policy checks without passing it to the handler. A platform error may
// accompany useful JSON. After the handler returns, calls fail with [errcode.FailedPrecondition].
//
// See [Declare and discover an action].
//
// [Declare and discover an action]: https://alonabot.github.io/en/docs/develop/adapter-extensions#declare-and-discover-an-action
func (a *Client) Call(name string, version uint32, params any) (json.RawMessage, error) {
	return a.target().Call("", name, version, params)
}

// CallApproved submits the Agent's approval for this action on the bound target.
// An empty model uses the ordinary confirmation policy.
//
//	body, err := client.CallApproved(name, version, params, model)
//
// See [Declare and discover an action].
//
// [Declare and discover an action]: https://alonabot.github.io/en/docs/develop/adapter-extensions#declare-and-discover-an-action
func (a *Client) CallApproved(name string, version uint32, params any, model string) (json.RawMessage, error) {
	return a.target().CallApproved("", name, version, params, model)
}
