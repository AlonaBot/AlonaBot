package sdk

import (
	"encoding/json"
	"sync/atomic"

	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
)

// AdapterClient carries the trusted adapter, instance and account IDs of a handler.
// Obtain it with a callback context's Adapter method and use it before that callback returns.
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
	epoch    uint64
}

// Adapter captures the identity of the current target or account event while the handler is active.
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

// AdapterID returns the adapter's platform ID.
func (a *AdapterClient) AdapterID() string {
	if live := a.discovered.Load(); live != nil {
		return live.platform
	}
	return a.adapterID
}

// InstanceID returns the configured instance ID.
func (a *AdapterClient) InstanceID() string { return a.instanceID }

// AccountID returns the platform account ID.
func (a *AdapterClient) AccountID() string {
	if live := a.discovered.Load(); live != nil {
		return live.account
	}
	return a.accountID
}

// Session returns the default chat's SID, or an empty string for an account event.
func (a *AdapterClient) Session() string { return a.session }

// Call executes a platform action in the handler's default chat or account.
//
//	body, err := client.Call(name, version, params)
//
// Core selects the target from the declared action scope. See [AdapterClient.CallAction]
// for the action name, version, encoding and error contract.
func (a *AdapterClient) Call(name string, version uint32, params any) (json.RawMessage, error) {
	return a.CallAction("", name, version, params)
}

// CallAction executes a platform action and returns its raw JSON result.
//
//	body, err := client.CallAction("mybot:group:42", name, version, params)
//
// Pass the action's qualified name, nonzero declared version and JSON-encodable
// parameters that match its input schema. to is a chat SID for a chat action or
// an instance ID for an account action. An empty to asks Core to use the
// handler's identity according to the action scope.
//
// Core checks the target and action permissions before dispatch. A platform
// error can accompany a result. After the handler returns, calls fail with
// [errcode.FailedPrecondition].
func (a *AdapterClient) CallAction(to string, name string, version uint32, params any) (json.RawMessage, error) {
	if !a.context.active.Load() {
		return nil, errcode.FailedPrecondition.New("handler context has expired")
	}
	selected := a.session
	if selected == "" {
		selected = a.instanceID
	}
	if to != "" && to != selected {
		// A different target must get its own authorization, not this client's epoch.
		return a.context.platformAction(to, name, version, params)
	}
	account, epoch := a.accountID, uint64(0)
	if live := a.discovered.Load(); live != nil {
		account, epoch = live.account, live.epoch
	}
	return registry.CallSelectedAction(a.context.ctx, a.context.inbound, selected, name, version, params, epoch, account)
}
