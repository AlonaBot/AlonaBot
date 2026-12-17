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

// AdapterAction describes one declared action version visible to this caller.
// Status answers whether the running instance implements it. Availability
// answers whether it can run at this target; an unresolved platform check
// leaves it unknown. Neither value authorizes a later request.
type AdapterAction struct {
	Name             string // Qualified platform name, e.g. demo.inspect_chat.
	Version          uint32
	Scope            adapter.ActionScope
	Description      string
	ParamsSchemaJSON json.RawMessage
	ResultSchemaJSON json.RawMessage
	ExampleJSON      json.RawMessage // Empty when the author supplied no example.
	Effect           tool.Effect     // Descriptive only; not an authorization decision.
	Policy           tool.Policy     // Effective Agent policy. Denied actions are omitted.
	Status           message.SupportStatus
	Availability     message.SupportStatus
}

// AdapterMessage describes a standard format or a versioned extension.
// For extensions, Inbound and Outbound describe the declared directions;
// MessageFormat.Status reports current send support. A receive-only format
// can therefore appear here even when sending it is unsupported.
type AdapterMessage struct {
	message.MessageFormat
	Inbound  bool
	Outbound bool
}

// AdapterEvent identifies a registered platform event and its payload schema.
type AdapterEvent struct {
	Name       string
	Version    uint32
	Account    bool // True for events that need no conversation target.
	SchemaJSON json.RawMessage
}

// AdapterDiscovery is a point-in-time view of one authorized target.
// Changing the target, account, registration or policy can make it stale.
// A listing is not a lease: Core checks the actual request again.
//
// List methods copy the outer slice. Treat nested data, including schema
// bytes and permission implications, as read-only. Lookup methods return
// the zero value and false when the requested key is absent.
type AdapterDiscovery struct {
	AdapterID, InstanceID, AccountID string
	actions                          []AdapterAction
	messages                         []AdapterMessage
	events                           []AdapterEvent
	permissions                      []permission.Declaration
	combinations                     []message.CombinationRule
}

// AdapterFor selects a conversation SID or an instance ID for this callback.
//
//	client, err := ctx.AdapterFor("bot:group:42")
//
// An empty to uses the current target, or the current account for an
// account event. A nonempty target is selected locally; this neither
// contacts the adapter nor grants access. [AdapterClient.Discover] resolves
// its live platform and account. Use a fresh client for a different target.
//
// An expired callback returns [errcode.FailedPrecondition]. With no default
// identity, an empty to returns [errcode.NoDefaultTarget].
//
// See [Declare and discover an action].
//
// [Declare and discover an action]: https://alonabot.github.io/en/docs/develop/adapter#declare-and-discover-an-action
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

// Discover reads the selected instance's current catalog through Core.
//
//	catalog, err := client.Discover()
//	if err != nil {
//		return err
//	}
//	op, found := catalog.Action("demo.inspect_chat", 1)
//
// The first successful call pins this client to one account and registry
// epoch. Repeating the query can refresh policy, but never rebinds the
// client to a replacement instance. If the identity changes, select the
// target again. A failed query returns no partial catalog.
//
// An expired callback returns [errcode.FailedPrecondition]. A replaced
// instance returns [errcode.Unavailable]. A missing catalog returns
// [errcode.Unsupported]; it does not mean that a particular action failed.
//
// See [Declare and discover an action].
//
// [Declare and discover an action]: https://alonabot.github.io/en/docs/develop/adapter#declare-and-discover-an-action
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

	// 3. Publish the identity as one unit. Even concurrent discoveries must
	// agree on the generation before subsequent calls may reuse this client.
	live := &discoveredAccount{platform: catalog.AdapterID, account: catalog.AccountID, epoch: result.RegistryEpoch}
	if !a.discovered.CompareAndSwap(nil, live) && *a.discovered.Load() != *live {
		return nil, errcode.Unavailable.New("adapter instance changed; select the target again")
	}
	return catalog, nil
}

// newAdapterDiscovery separates registered formats from current send support.
// A missing extension in the outbound response does not erase its inbound
// declaration. Reject an unknown action policy instead of defaulting to allow.
func newAdapterDiscovery(result *pb.AdapterDiscoverResponse) (*AdapterDiscovery, error) {
	// 1. Decode Core's visible actions; reject unknown policy values instead of widening access.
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

	// 2. Join the live send catalog to declarations by both name and version.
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

	// 3. Expose event schemas and role definitions separately from actions.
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

// Action looks up a qualified action name and an exact version.
//
//	op, found := catalog.Action("demo.inspect_chat", 1)
//
// A missing or hidden version returns false. It never falls back to another
// version; check both Status and Availability before planning a call.
//
// See [Declare and discover an action].
//
// [Declare and discover an action]: https://alonabot.github.io/en/docs/develop/adapter#declare-and-discover-an-action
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

// Message finds the exact name and version of a standard or extension format.
//
//	format, found := catalog.Message("text", 1)
//
// A match alone does not imply that the target can receive the format.
// Check the direction and send status on [AdapterMessage].
//
// See [Declare message formats].
//
// [Declare message formats]: https://alonabot.github.io/en/docs/develop/adapter#declare-message-formats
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

// Event finds the sole declaration for a qualified platform event name.
//
//	event, found := catalog.Event("demo.member_updated")
//
// The returned declaration carries its payload version and account scope.
//
// See [Platform-specific events and segments].
//
// [Platform-specific events and segments]: https://alonabot.github.io/en/docs/develop/adapter#platform-specific-events-and-segments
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

// Permission looks up a platform role declaration and its implications.
//
//	role, found := catalog.Permission("demo.moderator")
//
// The result describes the role, not whether the caller holds it.
//
// See [Platform permissions].
//
// [Platform permissions]: https://alonabot.github.io/en/docs/develop/adapter#platform-permissions
func (d *AdapterDiscovery) Permission(name string) (permission.Declaration, bool) {
	for _, p := range d.permissions {
		if p.Name == name {
			return p, true
		}
	}
	return permission.Declaration{}, false
}
