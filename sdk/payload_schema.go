package sdk

import (
	"fmt"
	"reflect"

	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
	"github.com/google/jsonschema-go/jsonschema"
)

// bindPayloadSchema adds an inferred schema for ordinary builds and resolves the validator from the Session's resource map.
func bindPayloadSchema[T any](p *Plugin, id string, toolInput bool) (*jsonschema.Resolved, error) {
	resources := p.binding.Resources
	if resources.InferSchemas {
		if _, exists := resources.ServiceSchemas[id]; !exists {
			raw, err := registry.InferPayloadSchema(reflect.TypeFor[T](), false)
			if err != nil {
				return nil, err
			}
			resources.ServiceSchemas[id] = raw
		}
	}
	schema, err := registry.ResolveSchema(resources.ServiceSchemas, id)
	if err == nil && resources.InferSchemas && toolInput && schema.Schema().Type != "object" {
		return nil, fmt.Errorf("tool input must encode a JSON object: %v", reflect.TypeFor[T]())
	}
	return schema, err
}
