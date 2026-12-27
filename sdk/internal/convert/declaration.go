package convert

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/internal/expr"
	"github.com/AlonaBot/AlonaBot/sdk/internal/messagecodec"
	"github.com/AlonaBot/AlonaBot/sdk/message"
	"github.com/AlonaBot/AlonaBot/sdk/permission"
	"github.com/google/jsonschema-go/jsonschema"
)

type declaration struct {
	name    string
	version uint32
	schema  string
	err     error
}

// ExtensionDeclaration carries a type-derived declaration with optional display metadata.
type ExtensionDeclaration struct {
	declaration
	description       string // Optional description shown to callers.
	inbound, outbound bool
	example           string // Encoded payload example. Empty omits it from Core's registration validation.
}

// EventDeclaration carries the identity and schema of an adapter extension event.
type EventDeclaration struct {
	declaration
	scope pb.EventScope
}

// ActionDeclaration carries the action scope and type-derived parameter and result schemas, with any inference errors.
type ActionDeclaration struct {
	params               declaration
	result               declaration
	scope                int
	description, example string
	effect               pb.ToolEffect
	permission           permission.Permission
	chatTypes            []pb.ChatType
}

// Describe returns a copy with discovery metadata. An example encoding
// error is joined with parameter schema errors so neither is lost at
// freeze. Core derives the default Agent policy from effect.
func (d ActionDeclaration) Describe(description string, example string, effect pb.ToolEffect, required permission.Permission, err error) ActionDeclaration {
	d.description = description
	d.example = example
	d.effect = effect
	d.permission = required
	d.params.err = errors.Join(d.params.err, err)
	return d
}

// AllowChatTypes returns a copy restricted to the given chat types.
// An empty list leaves the action unrestricted for backward compatibility.
func (d ActionDeclaration) AllowChatTypes(types []pb.ChatType) ActionDeclaration {
	d.chatTypes = slices.Clone(types)
	return d
}

// PermissionDeclaration contains a platform permission, implied permissions and a label key.
type PermissionDeclaration = permission.Declaration

// Descriptor collects the declarations that the adapter package sends to Core.
type Descriptor struct {
	AdapterID    string
	Formats      []message.Format
	Combinations []message.CombinationRule
	Capabilities []message.Capability
	Extensions   []ExtensionDeclaration
	Permissions  []PermissionDeclaration
	Events       []EventDeclaration
	Actions      []ActionDeclaration
}

// declare builds a registration schema for a struct payload, storing any inference or encoding error.
func declare[T any](name string, version uint32) declaration {
	d := declaration{name: name, version: version}
	if reflect.TypeFor[T]().Kind() != reflect.Struct {
		d.err = fmt.Errorf("declaration %q payload must be a struct", name)
		return d
	}

	schema, err := messagecodec.Schema[T]()
	if err != nil {
		d.err = fmt.Errorf("declaration %q schema: %w", name, err)
		return d
	}

	raw, err := json.Marshal(schema)
	if err != nil {
		d.err = fmt.Errorf("declaration %q schema: %w", name, err)
		return d
	}
	d.schema = string(raw)
	return d
}

// DeclareExtensionFrom snapshots the format identity, JSON and directions
// from one registration. The supplied error travels with the declaration;
// descriptor conversion must fail rather than publish a partial format.
func DeclareExtensionFrom(binding FormatBinding, err error) ExtensionDeclaration {
	format := binding.Format
	return ExtensionDeclaration{
		declaration: declaration{name: format.Name, version: format.Version, schema: string(format.SchemaJSON), err: err},
		description: format.Description, example: string(format.ExampleJSON), inbound: binding.Inbound, outbound: binding.Outbound,
	}
}

// Outbound reports whether the registered extension can be sent.
func (d ExtensionDeclaration) Outbound() bool { return d.outbound }

// ResolveExtension compiles the schema in the declaration that will be sent to Core.
func ResolveExtension(d ExtensionDeclaration) (*validate.ExtensionSchema, error) {
	return validate.ResolveExtensionSchema(d.name, d.schema)
}

// Name returns the full extension name.
func (d ExtensionDeclaration) Name() string { return d.name }

// Version returns the extension payload version.
func (d ExtensionDeclaration) Version() uint32 { return d.version }

// DeclareEvent derives the JSON schema for the adapter event payload.
func DeclareEvent[T any](name string, version uint32, scope pb.EventScope) EventDeclaration {
	return EventDeclaration{declaration: declare[T](name, version), scope: scope}
}

// DeclareAction derives the parameter and result schemas. P must be a struct. Result objects allow extra properties where inference would otherwise forbid them.
func DeclareAction[P, R any](name string, version uint32, scope int) ActionDeclaration {
	d := ActionDeclaration{params: declare[P](name, version), result: declaration{name: name, version: version}, scope: scope}
	schema, err := messagecodec.ResultSchema[R]()
	if err != nil {
		d.result.err = fmt.Errorf("action %q result schema: %w", name, err)
		return d
	}
	// Platform responses may carry additional JSON beyond the typed view.
	// Only the result is widened; input constraints remain unchanged.
	allowResultProperties(schema)
	raw, err := json.Marshal(schema)
	if err != nil {
		d.result.err = fmt.Errorf("action %q result schema: %w", name, err)
		return d
	}
	d.result.schema = string(raw)
	return d
}

// allowResultProperties removes inferred restrictions on extra struct fields in schema and its children. It preserves map value constraints and accepts nil.
func allowResultProperties(schema *jsonschema.Schema) {
	if schema == nil {
		return
	}
	if schema.AdditionalProperties != nil && schema.AdditionalProperties.Not != nil {
		schema.AdditionalProperties = nil
	}
	for _, property := range schema.Properties {
		allowResultProperties(property)
	}
	allowResultProperties(schema.Items)
	allowResultProperties(schema.AdditionalProperties)
}

// DescriptorToProto encodes an adapter descriptor for registration. It returns the first stored declaration error instead of a partial descriptor.
func DescriptorToProto(d *Descriptor) (*pb.AdapterDescriptor, error) {
	out := &pb.AdapterDescriptor{AdapterId: d.AdapterID, Capabilities: CapabilitiesToProto(d.Capabilities), MessageFormats: MessageFormatsToProto(d.Formats), MessageCombinations: CombinationsToProto(d.Combinations)}
	for _, e := range d.Extensions {
		if e.err != nil {
			return nil, e.err
		}
		out.Extensions = append(out.Extensions, &pb.ExtensionDeclaration{Name: e.name, Version: e.version, SchemaJson: e.schema, Description: e.description, ExampleJson: e.example, Inbound: e.inbound, Outbound: e.outbound})
	}
	for _, e := range d.Events {
		if e.err != nil {
			return nil, e.err
		}
		out.Events = append(out.Events, &pb.EventDeclaration{Name: e.name, Version: e.version, SchemaJson: e.schema, Scope: e.scope})
	}
	for _, p := range d.Permissions {
		out.Permissions = append(out.Permissions, &pb.PermissionDeclaration{Name: p.Name, Implies: p.Implies, LabelKey: p.LabelKey})
	}
	for _, a := range d.Actions {
		if a.params.err != nil {
			return nil, a.params.err
		}
		if a.result.err != nil {
			return nil, a.result.err
		}
		out.Actions = append(out.Actions, &pb.ActionDeclaration{Name: a.params.name, Version: a.params.version, Scope: pb.ActionScope(a.scope), ParamsSchemaJson: a.params.schema, ResultSchemaJson: a.result.schema, Description: a.description, ExampleJson: a.example, Effect: a.effect, Permission: expr.Tree(a.permission), AllowedChatTypes: slices.Clone(a.chatTypes)})
	}
	return out, nil
}

// ActionRequestToProto encodes action parameters and maps a SID to To or an
// instance name to AdapterInstanceId. An empty target leaves both fields empty.
func ActionRequestToProto(to string, name string, version uint32, params any) (*pb.ActionRequest, error) {
	raw, err := json.Marshal(params)
	if err != nil {
		return nil, errcode.InvalidArgument.New("encode action params: " + err.Error())
	}
	request := &pb.ActionRequest{Name: name, Version: version, ParamsJson: string(raw)}
	if !strings.ContainsRune(to, ':') {
		request.AdapterInstanceId = to
		return request, nil
	}
	request.To, err = TargetToProto(to)
	return request, err
}

// Name returns the full action name.
func (d ActionDeclaration) Name() string { return d.params.name }

// Version returns the action version.
func (d ActionDeclaration) Version() uint32 { return d.params.version }
