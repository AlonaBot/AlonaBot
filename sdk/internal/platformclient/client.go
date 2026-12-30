// Package platformclient binds platform calls to the lifetime of an SDK invocation.
package platformclient

import (
	"context"
	"encoding/json"
	"sync/atomic"

	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
)

// State keeps the callback and its target private when converted to a platform client.
type State struct {
	actionCall
	target *Target
}

// Target gives the platform package access to the selected target.
func (s *State) Target() *Target { return s.target }

// Target holds the initial identity and the registration pinned by discovery.
type Target struct {
	Ctx        context.Context
	Inbound    *wire.Inbound
	Active     func() bool
	Other      registry.ActionCall
	AdapterID  string
	InstanceID string
	AccountID  string
	Session    string
	Discovered atomic.Pointer[DiscoveredAccount] // Published only after an authorized, successful discovery.
}

// DiscoveredAccount keeps the platform identity and its registry epoch in one atomic snapshot.
type DiscoveredAccount struct {
	Platform string
	Account  string
	// Epoch identifies this registration in Core. Replacing the instance changes it,
	// even if the instance ID and action version stay the same.
	Epoch uint64
}

// Call reuses discovery only for the selected target.
func (a *Target) Call(to string, name string, version uint32, params any) (json.RawMessage, error) {
	return a.CallApproved(to, name, version, params, "")
}

// CallApproved binds an Agent approval to the discovered target only.
func (a *Target) CallApproved(to, name string, version uint32, params any, model string) (json.RawMessage, error) {
	if !a.Active() {
		return nil, errcode.FailedPrecondition.New("handler context has expired")
	}
	selected := a.Session
	if selected == "" {
		selected = a.InstanceID
	}
	if to != "" && to != selected {
		return a.Other(to, name, version, params)
	}

	// Only reuse this client's discovered account and registration for its original target.
	account, epoch := a.AccountID, uint64(0)
	if live := a.Discovered.Load(); live != nil {
		account, epoch = live.Account, live.Epoch
	}
	return registry.CallSelectedAction(a.Ctx, a.Inbound, selected, name, version, params, epoch, account, model)
}

type actionCall = registry.ActionCall

// New binds the selected identity and the handler lifetime to the same action callback.
func New(ctx context.Context, inbound *wire.Inbound, active func() bool, other registry.ActionCall, id, instance, account, session string) *State {
	c := &Target{Ctx: ctx, Inbound: inbound, Active: active, Other: other, AdapterID: id, InstanceID: instance, AccountID: account, Session: session}
	return &State{actionCall: c.Call, target: c}
}
