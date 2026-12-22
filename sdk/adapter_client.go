package sdk

import (
	"encoding/json"
	"sync/atomic"

	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
)

// AdapterClient sends requests to one target while the handler is running.
// Use Adapter or AdapterFor to get a client. Do not copy it after first use.
// If you select a target by ID, [AdapterClient.Discover] fills in its platform and account.
type AdapterClient struct {
	actionCall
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
	// epoch identifies this registration in Core. Replacing the instance changes it,
	// even if the instance ID and action version stay the same.
	epoch uint64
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
// [Declare and discover an action]: https://alonabot.github.io/en/docs/develop/adapter-extensions#declare-and-discover-an-action
func (c *invocation) Adapter() (*AdapterClient, error) {
	if !c.active.Load() {
		return nil, errcode.FailedPrecondition.New("handler context has expired")
	}
	target := c.target()
	client := &AdapterClient{context: c, adapterID: target.GetAdapterId(), instanceID: target.GetAdapterInstanceId(), accountID: target.GetAccountId(), session: c.Session()}
	client.actionCall = client.call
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
// policy checks without passing it to the handler. A platform error may
// accompany useful JSON. After the handler returns, calls fail with [errcode.FailedPrecondition].
//
// See [Declare and discover an action].
//
// [Declare and discover an action]: https://alonabot.github.io/en/docs/develop/adapter-extensions#declare-and-discover-an-action
func (a *AdapterClient) Call(name string, version uint32, params any) (json.RawMessage, error) {
	return a.call("", name, version, params)
}

// call reuses discovery only for the selected target.
func (a *AdapterClient) call(to string, name string, version uint32, params any) (json.RawMessage, error) {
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

	// Only reuse this client's discovered account and registration for its original target.
	account, epoch := a.accountID, uint64(0)
	if live := a.discovered.Load(); live != nil {
		account, epoch = live.account, live.epoch
	}
	return registry.CallSelectedAction(a.context.ctx, a.context.inbound, selected, name, version, params, epoch, account)
}
