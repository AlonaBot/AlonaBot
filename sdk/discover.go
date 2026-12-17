package sdk

import (
	"encoding/json"
	"slices"
	"strings"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	adapter "github.com/AlonaBot/AlonaBot/sdk/internal/adapterhost"
	"github.com/AlonaBot/AlonaBot/sdk/internal/convert"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
	"github.com/AlonaBot/AlonaBot/sdk/message"
	"github.com/AlonaBot/AlonaBot/sdk/permission"
	"github.com/AlonaBot/AlonaBot/sdk/tool"
)

// AdapterAction describes one version of a platform action. Availability is
// unknown until the adapter can decide without trying the operation.
type AdapterAction struct {
	Name             string
	Version          uint32
	Scope            adapter.ActionScope
	Description      string
	ParamsSchemaJSON json.RawMessage
	ResultSchemaJSON json.RawMessage
	ExampleJSON      json.RawMessage
	Effect           tool.Effect
	Policy           tool.Policy
	Status           message.SupportStatus
	Availability     message.SupportStatus
}

// AdapterMessage separates the registered directions from target send support.
type AdapterMessage struct {
	message.MessageFormat
	Inbound  bool
	Outbound bool
}

// AdapterEvent identifies a registered platform event and its payload schema.
type AdapterEvent struct {
	Name       string
	Version    uint32
	Account    bool
	SchemaJSON json.RawMessage
}

// AdapterDiscovery is an authorized snapshot, not a grant to execute a later call.
type AdapterDiscovery struct {
	AdapterID, InstanceID, AccountID string
	actions                          []AdapterAction
	messages                         []AdapterMessage
	events                           []AdapterEvent
	permissions                      []permission.Declaration
	combinations                     []message.CombinationRule
}

// AdapterFor selects a SID or account instance without changing the caller's
// identity. An empty target selects the current account or conversation.
//
//	client, err := ctx.AdapterFor("bot:group:42")
//
// Discover resolves platform and account identities through Core. See https://alonabot.github.io/en/docs/develop/adapter.
func (c messageContext) AdapterFor(to string) (*AdapterClient, error) {
	if to == "" {
		return c.call.Adapter()
	}
	if !c.call.active.Load() {
		return nil, errcode.FailedPrecondition.New("handler context has expired")
	}
	client := &AdapterClient{context: c.call, instanceID: to}
	if strings.ContainsRune(to, ':') {
		target, err := convert.TargetToProto(to)
		if err != nil {
			return nil, err
		}
		client.instanceID = target.AdapterInstanceId
		client.session = to
	}
	return client, nil
}

// Discover resolves the current live instance, its action policies and formats.
// The result becomes stale on a target, account, session or policy change.
//
//	catalog, err := client.Discover()
//
// See https://alonabot.github.io/en/docs/develop/adapter.
func (a *AdapterClient) Discover() (*AdapterDiscovery, error) {
	// 1. Send the selected target inside the original handler's call chain.
	if !a.context.active.Load() {
		return nil, errcode.FailedPrecondition.New("handler context has expired")
	}
	req := &pb.AdapterDiscoverRequest{}
	if a.session != "" {
		target, err := convert.TargetToProto(a.session)
		if err != nil {
			return nil, err
		}
		target.AdapterId = a.adapterID
		target.AccountId = a.accountID
		req.To = target
	} else {
		req.AdapterInstanceId = a.instanceID
	}
	result, err := registry.Proto[*pb.AdapterDiscoverRequest, *pb.AdapterDiscoverResponse](wire.ServiceAdapterDiscover).Call(a.context.ctx, req)
	if err != nil {
		return nil, err
	}

	// 2. Reject an account replacement between obtaining a handler and discovering its catalog.
	if result.Target.GetAdapterInstanceId() != a.instanceID || (a.accountID != "" && result.Target.GetAccountId() != a.accountID) || (a.adapterID != "" && result.Target.GetAdapterId() != a.adapterID) {
		return nil, errcode.Unavailable.New("adapter identity changed during discovery")
	}
	catalog, err := newAdapterDiscovery(result)
	if err != nil {
		return nil, err
	}
	live := &discoveredAccount{platform: catalog.AdapterID, account: catalog.AccountID, epoch: result.RegistryEpoch}
	if !a.discovered.CompareAndSwap(nil, live) && *a.discovered.Load() != *live {
		return nil, errcode.Unavailable.New("adapter instance changed; select the target again")
	}
	return catalog, nil
}

// newAdapterDiscovery maps descriptor facts and current support without exposing wire records.
func newAdapterDiscovery(result *pb.AdapterDiscoverResponse) (*AdapterDiscovery, error) {
	d := &AdapterDiscovery{AdapterID: result.Target.AdapterId, InstanceID: result.Target.AdapterInstanceId, AccountID: result.Target.AccountId}
	for _, entry := range result.Actions {
		spec := entry.Declaration
		policy := tool.PolicyAllow
		switch entry.Policy {
		case pb.ToolPolicy_TOOL_POLICY_ALLOW:
		case pb.ToolPolicy_TOOL_POLICY_CONFIRM:
			policy = tool.PolicyConfirm
		default:
			return nil, errcode.Internal.New("invalid discovered action policy")
		}
		d.actions = append(d.actions, AdapterAction{Name: spec.Name, Version: spec.Version, Scope: adapter.ActionScope(spec.Scope), Description: spec.Description, Effect: tool.Effect(spec.Effect), Policy: policy, ParamsSchemaJSON: json.RawMessage(spec.ParamsSchemaJson), ResultSchemaJSON: json.RawMessage(spec.ResultSchemaJson), ExampleJSON: json.RawMessage(spec.ExampleJson), Status: convert.SupportStatusFromProto(entry.Support), Availability: convert.SupportStatusFromProto(entry.Availability)})
	}
	formats := convert.OutboundDescriptionFromProto(result.Messages)
	d.combinations = formats.Combinations
	for _, f := range formats.Formats {
		d.messages = append(d.messages, AdapterMessage{MessageFormat: f, Outbound: f.Status == message.SupportSupported})
	}
	for _, ext := range result.Extensions {
		f := message.MessageFormat{Name: ext.Name, Version: ext.Version, AdapterID: d.AdapterID, Description: ext.Description, SchemaJSON: json.RawMessage(ext.SchemaJson), ExampleJSON: json.RawMessage(ext.ExampleJson), Status: message.SupportUnsupported}
		for _, current := range formats.Extensions {
			if current.Name == ext.Name && current.Version == ext.Version {
				f = current
				break
			}
		}
		d.messages = append(d.messages, AdapterMessage{MessageFormat: f, Inbound: ext.Inbound, Outbound: ext.Outbound})
	}
	for _, e := range result.Events {
		d.events = append(d.events, AdapterEvent{Name: e.Name, Version: e.Version, Account: e.Scope == pb.EventScope_EVENT_SCOPE_ACCOUNT, SchemaJSON: json.RawMessage(e.SchemaJson)})
	}
	for _, p := range result.Permissions {
		d.permissions = append(d.permissions, permission.Declaration{Name: p.Name, LabelKey: p.LabelKey, Implies: p.Implies})
	}
	return d, nil
}

// Actions lists the platform operations visible to this caller.
func (d *AdapterDiscovery) Actions() []AdapterAction { return slices.Clone(d.actions) }

// Action looks up one exact version without silently selecting a newer one.
func (d *AdapterDiscovery) Action(name string, version uint32) (AdapterAction, bool) {
	for _, a := range d.actions {
		if a.Name == name && a.Version == version {
			return a, true
		}
	}
	return AdapterAction{}, false
}

// Messages includes standard and extension formats, including receive-only extensions.
func (d *AdapterDiscovery) Messages() []AdapterMessage { return slices.Clone(d.messages) }

// Message looks up one exact format version.
func (d *AdapterDiscovery) Message(name string, version uint32) (AdapterMessage, bool) {
	for _, m := range d.messages {
		if m.Name == name && m.Version == version {
			return m, true
		}
	}
	return AdapterMessage{}, false
}

// Combinations describes how the instance composes outgoing formats.
func (d *AdapterDiscovery) Combinations() []message.CombinationRule {
	return slices.Clone(d.combinations)
}

// Events lists the platform's extension events.
func (d *AdapterDiscovery) Events() []AdapterEvent { return slices.Clone(d.events) }

// Event looks up the single registered event with this name.
func (d *AdapterDiscovery) Event(name string) (AdapterEvent, bool) {
	for _, e := range d.events {
		if e.Name == name {
			return e, true
		}
	}
	return AdapterEvent{}, false
}

// Permissions lists platform role declarations, not Agent tool permissions.
func (d *AdapterDiscovery) Permissions() []permission.Declaration {
	return slices.Clone(d.permissions)
}

// Permission finds the declared role and its implied platform permissions.
func (d *AdapterDiscovery) Permission(name string) (permission.Declaration, bool) {
	for _, p := range d.permissions {
		if p.Name == name {
			return p, true
		}
	}
	return permission.Declaration{}, false
}
