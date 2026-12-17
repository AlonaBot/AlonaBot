package adapter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"sync"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/componentresources"
	"github.com/AlonaBot/AlonaBot/internal/inproc"
	"github.com/AlonaBot/AlonaBot/sdk/component"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/internal/convert"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

// FormatPolicy supplements support for a standard format with media sources and text limits. Omitted fields mean no declaration.
type FormatPolicy struct {
	Sources          []message.MediaSourceName
	TextLimit        *message.TextLimit
	ButtonLabelLimit *message.TextLimit
}

// ActionBinding is the checked result of a chat or account definition's Handle method.
type ActionBinding[I Instance] interface {
	Declaration() (ActionDeclaration, error)
	Invoke(I, context.Context, string, json.RawMessage) (json.RawMessage, *errcode.Error)
}

// Registry builds the declarations and dispatch table for instances of one adapter. Each Session freezes a snapshot, so later changes apply only to later Sessions.
//
// Start with [NewRegistry]. Register extension senders with [Registry.Messages], platform actions with [Registry.Actions] and event and permission declarations with [Registry.Events] and [Registry.Permissions].
//
// # Freezing
//
// I may be an interface; the freeze uses its static method set, and extra
// methods on a production account's dynamic type do not add capabilities.
// [CommandSynchronizer] and [CommandMenuController] share the commands.sync
// capability name; the operation catalog, menu configuration and direct RPCs
// each admit calls by the frozen interface eligibility. Each Session freezes the
// declarations and dispatch table before the runtime lock and business
// preparation, and registration, operation discovery and dispatch share that
// snapshot. [Descriptor.Validate] collects the errors.
//
// When the declarations are invalid, the Session completes only the
// authenticated handshake and then reports the REGISTER phase and a typed code
// through SESSION_ERROR, before the runtime lock, configuration preparation,
// HTTP listener, configuration snapshot and PREPARED. Duplicate events are
// detected by name, and duplicate extensions and actions by name and version;
// both report ALREADY_EXISTS. The adapter logs the full aggregated cause, and
// Core receives the safe message "invalid adapter descriptor".
type Registry[I Instance] struct {
	mu sync.Mutex // Serializes registration and snapshot creation. AdapterID is immutable.
	adapterMetadata
	metadataError error
	descriptor    Descriptor
	messages      []message.Registration
	actions       []ActionBinding[I]
	policies      map[message.FormatKey]FormatPolicy
	check         func(I, context.Context, string, message.Chain) (message.SupportStatus, *errcode.Error)
}

// NewRegistry creates a builder for adapterID and the instance method set I.
//
// Let the registry discover the standard send methods on your instance type.
//
//	registry := adapter.NewRegistry[*ShopInstance]("shop")
//
// Register a platform event and a typed action alongside standard send methods.
//
//	registry := adapter.NewRegistry[*ShopInstance]("shop").
//		Events(receipt).
//		Actions(restrict.Handle((*ShopInstance).Restrict))
//
// For ordinary builds, pass at most one Metadata value. ConfigSchema describes
// account configuration. Startup reports invalid resources and registration.
//
//	registry := adapter.NewRegistry[*ShopInstance]("shop", component.FromFS(files))
//
// See [Adapter project].
//
// [Adapter project]: https://alonabot.github.io/en/docs/develop/adapter#create-a-project
func NewRegistry[I Instance](adapterID string, metadata ...component.Metadata) *Registry[I] {
	m, err := componentresources.Declaration(metadata, func(value component.Metadata) componentresources.Metadata {
		return componentresources.WithPrivateMetadata(value, componentresources.Metadata{
			ID: value.ID, Name: value.Name, Version: value.Version, ConfigSchema: value.ConfigSchema, I18n: value.I18n, Assets: value.Assets,
		})
	})
	return &Registry[I]{adapterMetadata: inproc.BindMetadata(m), metadataError: err, descriptor: Descriptor{AdapterID: adapterID}, policies: make(map[message.FormatKey]FormatPolicy)}
}

// AdapterID returns the platform identifier passed to [NewRegistry].
func (r *Registry[I]) AdapterID() string { return r.descriptor.AdapterID }

// Messages adds the send and receive declarations for typed extensions.
//
//	registry.Messages(receipt.Handle((*ShopInstance).SendReceipt), broadcast.Directions(true, false))
//
// Use one registration per name and version. A standalone sender must
// accept this registry's instance type; chain senders and planners can
// declare directions without binding an individual method. These checks
// run when the registry freezes, not while the call is building the list.
//
// See [Declare message formats].
//
// [Declare message formats]: https://alonabot.github.io/en/docs/develop/adapter#declare-message-formats
func (r *Registry[I]) Messages(bindings ...message.Registration) *Registry[I] {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.messages = append(r.messages, bindings...)
	return r
}

// Support replaces the policy for a version 1 standard format.
//
//	registry.Support(message.StandardImage.Key(), adapter.FormatPolicy{Sources: []message.MediaSourceName{message.SourceHTTPSURL}})
//
// The registry copies policy. Registry freeze rejects unknown format keys. Use a sender method to declare actual standalone support.
// Whole-chain senders and planners declare every supported format. A standalone Markdown sender needs [TextSender].
func (r *Registry[I]) Support(format message.FormatKey, policy FormatPolicy) *Registry[I] {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.policies[format] = clonePolicy(policy)
	return r
}

// WithCombinations advertises message composition rules to format queries.
//
//	registry.WithCombinations(message.CombinationRule{Name: "image_text", Formats: []string{"image", "text"}, Description: "The adapter accepts image captions."})
//
// It copies the rules. Enforce the advertised constraints in [Registry.WithCheck] and the send implementation.
func (r *Registry[I]) WithCombinations(rules ...message.CombinationRule) *Registry[I] {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, rule := range rules {
		rule.Formats = slices.Clone(rule.Formats)
		rule.ExampleJSON = slices.Clone(rule.ExampleJSON)
		r.descriptor.Combinations = append(r.descriptor.Combinations, rule)
	}
	return r
}

// WithCapabilities adds explicit platform capability declarations.
//
//	registry.WithCapabilities(message.Capability{Name: "shop.orders", Version: 1, Supported: true})
//
// An explicit declaration for a derived capability must agree with its version and support status.
func (r *Registry[I]) WithCapabilities(capabilities ...message.Capability) *Registry[I] {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, capability := range capabilities {
		capability.TextLimit = cloneLimit(capability.TextLimit)
		r.descriptor.Capabilities = append(r.descriptor.Capabilities, capability)
	}
	return r
}

// WithCheck sets the callback that tests a chain's platform-specific composition.
//
//	registry.WithCheck((*ShopInstance).CheckMessage)
//
// Return [message.SupportUnknown] if the available metadata cannot decide. Use only the chain and known metadata. Avoid reading media, contacting the platform or writing state in this callback.
func (r *Registry[I]) WithCheck(check func(I, context.Context, string, message.Chain) (message.SupportStatus, *errcode.Error)) *Registry[I] {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.check = check
	return r
}

// Actions registers handlers for a specific instance type.
//
//	registry.Actions(restrict.Handle((*ShopInstance).Restrict))
//
// Use the same typed definition for client calls and handler binding.
// Freeze rejects a nil handler or a duplicate qualified name and version;
// a later binding does not override an earlier one.
//
// See [Declare and discover an action].
//
// [Declare and discover an action]: https://alonabot.github.io/en/docs/develop/adapter#declare-and-discover-an-action
func (r *Registry[I]) Actions(bindings ...ActionBinding[I]) *Registry[I] {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.actions = append(r.actions, bindings...)
	return r
}

// Events adds typed event declarations to the registry.
//
//	registry.Events(event.Chat[Receipt]("shop.receipt", 1))
//
// Register at most one version per event name.
func (r *Registry[I]) Events(definitions ...EventDefinition) *Registry[I] {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, d := range definitions {
		r.descriptor.Events = append(r.descriptor.Events, d.Declaration())
	}
	return r
}

// Permissions adds platform permission declarations to the registry.
//
//	registry.Permissions(permission.Platform("shop.moderator").Implies(permission.ChatAdmin))
//
// Registry freeze validates permission names and implied relationships.
func (r *Registry[I]) Permissions(definitions ...PermissionDefinition) *Registry[I] {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, d := range definitions {
		permission := d.Declaration()
		permission.Implies = slices.Clone(permission.Implies)
		r.descriptor.Permissions = append(r.descriptor.Permissions, permission)
	}
	return r
}

// cloneLimit copies the limit, preserving nil for an unspecified limit.
func cloneLimit(limit *message.TextLimit) *message.TextLimit {
	if limit == nil {
		return nil
	}
	copy := *limit
	return &copy
}

// clonePolicy copies the media sources and both optional limits.
func clonePolicy(policy FormatPolicy) FormatPolicy {
	policy.Sources = slices.Clone(policy.Sources)
	policy.TextLimit = cloneLimit(policy.TextLimit)
	policy.ButtonLabelLimit = cloneLimit(policy.ButtonLabelLimit)
	return policy
}

// Bind pairs an adapter with the registry used by one Session.
//
//	bound := adapter.Bind(platform)
//	descriptor, err := bound.Freeze()
//
// Bind does not start an account. The first Freeze seals this binding's
// declarations and handlers, including validation failures. Create a new
// binding for a later Session instead of mutating a running one.
//
// See [Adapter and Instance interfaces].
//
// [Adapter and Instance interfaces]: https://alonabot.github.io/en/docs/develop/adapter#adapter-and-instance-interfaces
func Bind[I Instance](a Adapter[I]) *boundAdapter[I] {
	b := &boundAdapter[I]{owner: a, registry: a.Registry()}
	b.adapterSource = b.registry
	b.AdapterDispatch = registry.NewAdapterDispatch(b.checkMessage, b.send, func(rpc string) bool { return b.operations[rpc] }, func(raw any) {
		d := raw.(Descriptor)
		b.fixtureDescriptor = &d
	})
	return b
}

type sendSegment[I Instance] func(I, context.Context, string) (*message.SendResult, *errcode.Error)

type frozenExtension[I Instance] struct {
	schema *validate.ExtensionSchema
	// prepare validates and captures the payload before handing back a send operation; nil means no standalone sender.
	prepare func(message.Segment) (sendSegment[I], *errcode.Error)
}

// adapterMetadata keeps the bound registry resources private to internal launchers.
type adapterMetadata = inproc.AdapterMetadata

// adapterSource retains the selected registry without exposing its declaration.
type adapterSource interface{ inproc.AdapterSource }

// boundAdapter keeps one Session's declarations and dispatch tables together.
// Freeze publishes both through once, so discovery and invocation cannot
// observe different registrations for the same name and version.
type boundAdapter[I Instance] struct {
	adapterSource
	registry.AdapterDispatch[Instance]
	owner             Adapter[I]
	registry          *Registry[I]
	once              sync.Once // Publishes descriptor, validation tables and dispatch together.
	descriptor        Descriptor
	freezeError       error // Kept with the snapshot; a failed freeze does not publish partial declarations.
	standards         map[message.FormatKey]func(message.Segment) sendSegment[I]
	operations        map[string]bool // Standard RPC support derived from I, read-only after freeze.
	extensions        map[message.FormatKey]frozenExtension[I]
	fixtureDescriptor *Descriptor // Declarations supplied only by in-process fixtures.
	actions           map[message.FormatKey]ActionBinding[I]
	check             func(I, context.Context, string, message.Chain) (message.SupportStatus, *errcode.Error)
	chain             bool // Derived from I's static method set, not the dynamic account type.
	planner           bool // Enables plan dispatch before whole-chain and standalone senders.
	definitions       *validate.Definitions
	formats           *pb.MessageDescription
}

// Owner returns the adapter that supplies build resources and HTTP routes.
func (b *boundAdapter[I]) Owner() any { return b.owner }

// AdapterID returns the bound registry's platform identifier.
func (b *boundAdapter[I]) AdapterID() string { return b.registry.descriptor.AdapterID }

// NewSession creates an unfrozen binding from the adapter's current registry.
func (b *boundAdapter[I]) NewSession() *boundAdapter[I] {
	return Bind(b.owner)
}

// Start starts the bound adapter's account instance.
func (b *boundAdapter[I]) Start(ctx context.Context, req StartRequest, core Core) (Instance, error) {
	return b.owner.Start(NewContext(ctx, req, core))
}

// FreezeDescriptor exposes a copy of the frozen declarations to the host.
// The internal type keeps the public builder out of the host's import graph.
// Failure returns no descriptor, even if some declarations were valid.
func (b *boundAdapter[I]) FreezeDescriptor() (*convert.Descriptor, error) {
	d, err := b.Freeze()
	if err != nil {
		return nil, err
	}
	return (*convert.Descriptor)(d), nil
}

// Freeze builds this Session's descriptor and dispatch table once. On success it returns an independent descriptor. On failure it returns the stored validation error.
func (b *boundAdapter[I]) Freeze() (*Descriptor, error) {
	b.once.Do(func() {
		// 1. Lock the registry so declarations, methods and policies come from the same snapshot.
		r := b.registry
		r.mu.Lock()
		defer r.mu.Unlock()
		d := r.descriptor.clone()
		b.freezeError = r.metadataError
		b.check = r.check
		instance := reflect.TypeFor[I]()
		b.planner = instance.Implements(reflect.TypeFor[SendPlanner]())
		b.chain = b.planner || instance.Implements(reflect.TypeFor[ChainSender]())
		b.standards = make(map[message.FormatKey]func(message.Segment) sendSegment[I])
		b.extensions = make(map[message.FormatKey]frozenExtension[I])
		b.actions = make(map[message.FormatKey]ActionBinding[I])

		// 2. Index typed extensions and actions for dispatch, collecting any binding errors.
		bindExtension := func(e ExtensionDeclaration, prepare func(message.Segment) (sendSegment[I], *errcode.Error)) {
			d.Extensions = append(d.Extensions, e)
			schema, err := convert.ResolveExtension(e)
			if err != nil {
				b.freezeError = errors.Join(b.freezeError, err)
			}
			b.extensions[message.FormatKey{Name: e.Name(), Version: e.Version()}] = frozenExtension[I]{schema: schema, prepare: prepare}
		}
		for _, registered := range r.messages {
			binding, err := registered.MessageRegistration()
			if err != nil {
				b.freezeError = errors.Join(b.freezeError, err)
				continue
			}
			var prepare func(message.Segment) (sendSegment[I], *errcode.Error)
			switch {
			case binding.Prepare != nil:
				// Message registrations can cross package boundaries without an
				// instance type parameter. Reject a receiver mismatch before any send.
				if !instance.AssignableTo(binding.InstanceType) {
					b.freezeError = errors.Join(b.freezeError, fmt.Errorf("extension %q sender expects instance %s, got %s", binding.Format.Name, binding.InstanceType, instance))
					continue
				}
				prepare = func(segment message.Segment) (sendSegment[I], *errcode.Error) {
					send, safe := binding.Prepare(segment)
					if safe != nil {
						return nil, safe
					}
					return func(i I, ctx context.Context, to string) (*message.SendResult, *errcode.Error) {
						return send(i, ctx, to)
					}, nil
				}
			case binding.Outbound && !b.chain:
				b.freezeError = errors.Join(b.freezeError, fmt.Errorf("outgoing extension %q requires a standalone sender or chain sender", binding.Format.Name))
			}
			bindExtension(convert.DeclareExtensionFrom(binding, nil), prepare)
		}
		if b.fixtureDescriptor != nil {
			for _, e := range b.fixtureDescriptor.Extensions {
				bindExtension(e, nil)
			}
		}

		// Use the declaration's wire key, never the Go method name. Validation
		// below rejects duplicates before the map can serve requests.
		for _, binding := range r.actions {
			a, err := binding.Declaration()
			b.freezeError = errors.Join(b.freezeError, err)
			d.Actions = append(d.Actions, a)
			b.actions[message.FormatKey{Name: a.Name(), Version: a.Version()}] = binding
		}

		// 3. Derive standard formats from the instance method set, then validate and compile the complete descriptor.
		b.freezeError = errors.Join(b.freezeError, b.standardFormats(&d, r.policies, instance))
		if b.fixtureDescriptor != nil {
			b.applyFixtureFormats(&d)
		}
		for _, format := range d.Formats {
			if slices.Contains(format.Sources, message.SourcePlatformFile) {
				b.freezeError = errors.Join(b.freezeError, fmt.Errorf("message format %q declares platform_file, which is reserved for Core", format.Name))
			}
		}
		b.descriptor = d
		b.formats = &pb.MessageDescription{Formats: convert.MessageFormatsToProto(d.Formats)}
		b.freezeError = errors.Join(b.freezeError, d.Validate())
		if b.freezeError == nil {
			descriptor, err := convert.DescriptorToProto(&convert.Descriptor{AdapterID: d.AdapterID, Formats: d.Formats, Combinations: d.Combinations, Capabilities: d.Capabilities, Extensions: d.Extensions, Permissions: d.Permissions, Events: d.Events, Actions: d.Actions})
			if err != nil {
				b.freezeError = err
				return
			}
			b.definitions, b.freezeError = validate.CompileDefinitions(descriptor)
		}
	})
	if b.freezeError != nil {
		return nil, b.freezeError
	}
	d := b.descriptor.clone()
	return &d, nil
}

// Action invokes the binding for an exact qualified name and version.
// The host must pass an instance created by this binding after a successful
// freeze. A missing key returns [errcode.Unsupported]. Preserve partial JSON
// when the method also reports a platform error.
func (b *boundAdapter[I]) Action(instance Instance, ctx context.Context, to, name string, version uint32, raw json.RawMessage) (json.RawMessage, *errcode.Error) {
	binding, ok := b.actions[message.FormatKey{Name: name, Version: version}]
	if !ok {
		return nil, errcode.Unsupported.New("adapter action is not declared")
	}
	return binding.Invoke(instance.(I), ctx, to, raw)
}

// applyFixtureFormats replaces matching generated formats in d.Formats with the fixture's copies. Other descriptor fields are unchanged.
func (b *boundAdapter[I]) applyFixtureFormats(d *Descriptor) {
	configured := b.fixtureDescriptor.clone().Formats
	for i := range configured {
		if configured[i].Status == "" {
			configured[i].Status = message.SupportUnknown
		}
	}
	d.Formats = slices.DeleteFunc(d.Formats, func(standard message.MessageFormat) bool {
		return slices.ContainsFunc(configured, func(format message.MessageFormat) bool {
			return format.Name == standard.Name && format.Version == standard.Version
		})
	})
	d.Formats = append(d.Formats, configured...)
}
