package adapter

import (
	"slices"

	"github.com/AlonaBot/AlonaBot/sdk/event"
	"github.com/AlonaBot/AlonaBot/sdk/internal/convert"
	"github.com/AlonaBot/AlonaBot/sdk/message"
	"github.com/AlonaBot/AlonaBot/sdk/permission"
)

// ExtensionDeclaration holds a platform format declaration derived from a Go payload type.
type ExtensionDeclaration = convert.ExtensionDeclaration

// Extension derives a declaration for a platform-specific message segment.
//
//	receipt := adapter.Extension[Receipt]("shop.receipt", 1)
//
// T must be a struct. [Descriptor.Validate] reports schema errors before
// registration. To register a typed sender, use [message.ExtensionFormat]
// with [Handle] and [Registry.Messages].
func Extension[T any](name string, version uint32) ExtensionDeclaration {
	return convert.DeclareExtension[T](name, version)
}

// EventDeclaration describes an adapter event and the schema of its Go payload.
type EventDeclaration = event.Declaration

// PermissionDeclaration describes a platform permission, its implied permissions and its display label key.
type PermissionDeclaration = permission.Declaration

// Descriptor describes the capabilities and platform definitions an adapter registers with Core.
type Descriptor struct {
	AdapterID    string
	Formats      []message.MessageFormat   // Support declared for standard formats. An omitted format is reported as unknown by format queries.
	Combinations []message.CombinationRule // Rules advertised to callers. The adapter enforces them in its preflight and send paths.
	Capabilities []message.Capability
	Extensions   []ExtensionDeclaration
	Permissions  []PermissionDeclaration
	Events       []EventDeclaration
	Actions      []ActionDeclaration
}

// clone returns an independent descriptor for a Session, copying mutable format, capability and permission fields.
func (d Descriptor) clone() Descriptor {
	// 1. Copy formats and combination rules so later registrations cannot change this snapshot.
	d.Formats = slices.Clone(d.Formats)
	for i, f := range d.Formats {
		f.SchemaJSON = slices.Clone(f.SchemaJSON)
		f.ExampleJSON = slices.Clone(f.ExampleJSON)
		f.Sources = slices.Clone(f.Sources)
		f.TextLimit = cloneLimit(f.TextLimit)
		f.ButtonLabelLimit = cloneLimit(f.ButtonLabelLimit)
		d.Formats[i] = f
	}

	d.Combinations = slices.Clone(d.Combinations)
	for i, rule := range d.Combinations {
		rule.Formats = slices.Clone(rule.Formats)
		rule.ExampleJSON = slices.Clone(rule.ExampleJSON)
		d.Combinations[i] = rule
	}

	// 2. Copy capability limits and implied permissions. Typed declarations contain immutable values.
	d.Capabilities = slices.Clone(d.Capabilities)
	for i := range d.Capabilities {
		d.Capabilities[i].TextLimit = cloneLimit(d.Capabilities[i].TextLimit)
	}
	d.Extensions = slices.Clone(d.Extensions)
	d.Permissions = slices.Clone(d.Permissions)
	for i := range d.Permissions {
		d.Permissions[i].Implies = slices.Clone(d.Permissions[i].Implies)
	}
	d.Events = slices.Clone(d.Events)
	d.Actions = slices.Clone(d.Actions)
	return d
}

// Validate reports duplicate declarations, invalid names, invalid schemas and invalid examples.
//
//	err := descriptor.Validate()
//
// The SDK checks HTTP route registration separately.
func (d *Descriptor) Validate() error {
	return convert.ValidateDescriptor(&convert.Descriptor{
		AdapterID: d.AdapterID, Formats: d.Formats, Combinations: d.Combinations,
		Capabilities: d.Capabilities, Extensions: d.Extensions, Permissions: d.Permissions,
		Events: d.Events, Actions: d.Actions,
	})
}
