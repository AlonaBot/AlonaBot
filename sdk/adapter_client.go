package sdk

import (
	"encoding/json"
	"sync/atomic"

	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
)

// AdapterClient selects one target for the lifetime of its handler.
// Obtain a pointer through Adapter or AdapterFor; do not copy a client after
// first use. A client chosen by explicit ID may not know the platform or
// account until [AdapterClient.Discover] succeeds.
type AdapterClient struct {
	context    *invocation
	adapterID  string
	instanceID string
	accountID  string
	session    string
	discovered atomic.Pointer[discoveredAccount] // Published only after an authorized, successful discovery.
}

// discoveredAccount keeps the platform identity and its registry epoch in one atomic snapshot.
type discoveredAccount struct {
	platform string
	account  string
	epoch    uint64 // Core registration epoch; it changes on replacement, not on action version changes.
}

// Adapter captures the current target or the source of an account event.
//
//	client, err := ctx.Adapter()
//
// The selected identity belongs to the active callback. If there is no
// complete identity, the result is nil with [errcode.NoDefaultTarget].
// After the callback returns, selection fails with [errcode.FailedPrecondition].
//
// See [Declare and discover an action].
//
// [Declare and discover an action]: https://alonabot.github.io/en/docs/develop/adapter#declare-and-discover-an-action
func (c *invocation) Adapter() (*AdapterClient, error) {
	if !c.active.Load() {
		return nil, errcode.FailedPrecondition.New("handler context has expired")
	}
	target := c.target()
	client := &AdapterClient{context: c, adapterID: target.GetAdapterId(), instanceID: target.GetAdapterInstanceId(), accountID: target.GetAccountId(), session: c.Session()}
	if target == nil && c.event != nil {
		client.adapterID = c.event.GetAdapterId()
		client.instanceID = c.event.GetAdapterInstanceId()
		client.accountID = c.event.GetAccountId()
	}
	if client.adapterID == "" || client.instanceID == "" || client.accountID == "" {
		return nil, errcode.NoDefaultTarget.New("no default adapter identity")
	}
	return client, nil
}

// AdapterID returns the platform ID, which can be empty before discovery
// when the caller explicitly selected a target by SID or instance ID.
func (a *AdapterClient) AdapterID() string {
	if live := a.discovered.Load(); live != nil {
		return live.platform
	}
	return a.adapterID
}

// InstanceID returns the configured instance ID.
func (a *AdapterClient) InstanceID() string { return a.instanceID }

// AccountID returns the platform account ID, not the configured instance
// name. It can be empty until an explicitly selected target is resolved.
func (a *AdapterClient) AccountID() string {
	if live := a.discovered.Load(); live != nil {
		return live.account
	}
	return a.accountID
}

// Session returns the default chat's SID, or an empty string for an account event.
func (a *AdapterClient) Session() string { return a.session }

// Call invokes an action on the selected conversation or account.
//
//	body, err := client.Call("demo.inspect_chat", 1, params)
//
// For account-scoped operations, Core uses the selected conversation for
// policy checks without passing it to the handler. See [AdapterClient.CallAction]
// for the result and error contract.
//
// See [Declare and discover an action].
//
// [Declare and discover an action]: https://alonabot.github.io/en/docs/develop/adapter#declare-and-discover-an-action
func (a *AdapterClient) Call(name string, version uint32, params any) (json.RawMessage, error) {
	return a.CallAction("", name, version, params)
}

// CallAction invokes a qualified platform action and returns its raw JSON.
//
//	body, err := client.CallAction("bot:group:42", "demo.inspect_chat", 1, params)
//
// Pass a nonzero declared version and JSON-encodable params matching the
// input schema. Empty to uses this client's selection. The selected target
// also carries the identity pinned by [AdapterClient.Discover], if any.
// An explicit different SID or instance ID is authorized independently;
// it does not change this client's target or reuse its discovery results.
//
// A platform error can accompany useful data. Check err even when a body
// is present. After the handler returns, calls fail with
// [errcode.FailedPrecondition].
//
// See [Declare and discover an action].
//
// [Declare and discover an action]: https://alonabot.github.io/en/docs/develop/adapter#declare-and-discover-an-action
func (a *AdapterClient) CallAction(to string, name string, version uint32, params any) (json.RawMessage, error) {
	// 1. Resolve the target while the handler is active. A different target needs its own authorization.
	if !a.context.active.Load() {
		return nil, errcode.FailedPrecondition.New("handler context has expired")
	}
	selected := a.session
	if selected == "" {
		selected = a.instanceID
	}
	if to != "" && to != selected {
		return a.context.platformAction(to, name, version, params)
	}

	// 2. Carry the original target and its discovery snapshot together; never use it for another target.
	account, epoch := a.accountID, uint64(0)
	if live := a.discovered.Load(); live != nil {
		account, epoch = live.account, live.epoch
	}
	return registry.CallSelectedAction(a.context.ctx, a.context.inbound, selected, name, version, params, epoch, account)
}
