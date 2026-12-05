package plugintest

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"testing"

	"github.com/AlonaBot/AlonaBot/internal/inproc"
	"github.com/AlonaBot/AlonaBot/sdk/adapter"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

type fixturePermission struct{ value adapter.PermissionDeclaration }

func (d fixturePermission) Declaration() adapter.PermissionDeclaration { return d.value }

type fixtureEvent struct{ value adapter.EventDeclaration }

func (d fixtureEvent) Declaration() adapter.EventDeclaration { return d.value }

type fixtureAction struct{ value adapter.ActionDeclaration }

func (d fixtureAction) Declaration() adapter.ActionDeclaration                  { return d.value }
func (fixtureAction) EncodeParams(raw json.RawMessage) (json.RawMessage, error) { return raw, nil }
func (fixtureAction) DecodeParams(raw json.RawMessage) (json.RawMessage, error) { return raw, nil }
func (fixtureAction) EncodeResult(raw json.RawMessage) (json.RawMessage, error) { return raw, nil }
func (fixtureAction) DecodeResult(raw json.RawMessage) (json.RawMessage, error) { return raw, nil }

func (o *options) configureFixture(config *InstanceConfig) {
	if config.Capabilities == nil {
		config.Capabilities = slices.Clone(o.capabilities)
	}
	descriptor := config.Descriptor
	descriptor.AdapterID = config.AdapterID
	if reflect.DeepEqual(descriptor, adapter.Descriptor{AdapterID: config.AdapterID}) {
		descriptor = o.platform(config.AdapterID).descriptor
	}
	descriptor.AdapterID = config.AdapterID
	descriptor.Capabilities = slices.Clone(descriptor.Capabilities)
	for _, name := range config.Capabilities {
		if !slices.ContainsFunc(descriptor.Capabilities, func(c message.Capability) bool { return c.Name == name }) {
			descriptor.Capabilities = append(descriptor.Capabilities, message.Capability{Name: name, Version: 1, Supported: true})
		}
	}
	config.Descriptor = descriptor
}

func fixtureDeclarations[T any](t testing.TB, adapterID, category string, existing, next []T) []T {
	t.Helper()
	if len(next) == 0 {
		return existing
	}
	if len(existing) > 0 && !reflect.DeepEqual(existing, next) {
		t.Fatalf("conflicting %s declarations for adapter %q", category, adapterID)
	}
	return next
}

func mergeFixture(t testing.TB, descriptor, next adapter.Descriptor) adapter.Descriptor {
	id := next.AdapterID
	descriptor.AdapterID = id
	descriptor.Actions = fixtureDeclarations(t, id, "Actions", descriptor.Actions, next.Actions)
	descriptor.Events = fixtureDeclarations(t, id, "Events", descriptor.Events, next.Events)
	descriptor.Extensions = fixtureDeclarations(t, id, "Extensions", descriptor.Extensions, next.Extensions)
	descriptor.Permissions = fixtureDeclarations(t, id, "Permissions", descriptor.Permissions, next.Permissions)
	descriptor.Formats = fixtureDeclarations(t, id, "Formats", descriptor.Formats, next.Formats)
	descriptor.Combinations = fixtureDeclarations(t, id, "Combinations", descriptor.Combinations, next.Combinations)
	return descriptor
}

func fixtureCapabilities(config InstanceConfig) []inproc.AdapterCapability {
	var result []inproc.AdapterCapability
	for _, capability := range config.Descriptor.Capabilities {
		if !slices.Contains(config.Capabilities, capability.Name) {
			continue
		}
		value := inproc.AdapterCapability{Name: capability.Name, Version: capability.Version, Supported: capability.Supported}
		if limit := capability.TextLimit; limit != nil {
			value.TextLimit, value.TextUnit = limit.Max, int32(limit.Unit)
		}
		result = append(result, value)
	}
	return result
}

func bindFixtureAction[P, R any](definition adapter.ActionDefinition[P, R]) adapter.ActionBinding[*testInstance] {
	d := definition.Declaration()
	return adapter.HandleAction(definition, func(i *testInstance, ctx context.Context, to string, params P) (*adapter.ActionResult[R], *errcode.Error) {
		raw, err := definition.EncodeParams(params)
		if err != nil {
			return nil, errcode.InvalidArgument.New(err.Error())
		}
		result, safe := i.action(ctx, to, d.Name(), d.Version(), raw)
		if len(result) == 0 {
			return nil, safe
		}
		return &adapter.ActionResult[R]{Raw: result}, safe
	})
}
