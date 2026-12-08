package messagecodec

import (
	"reflect"

	native "github.com/AlonaBot/AlonaBot/contracts/message"
	"github.com/google/jsonschema-go/jsonschema"
)

const chainDefinition = "alonabot.chain"

// resourceType reports whether the original Go value type has a custom schema for a message resource.
func resourceType(t reflect.Type) bool {
	switch t {
	case reflect.TypeFor[native.MediaSource](), reflect.TypeFor[native.ReferenceSegment](), reflect.TypeFor[native.ButtonsSegment](), reflect.TypeFor[native.Chain]():
		return true
	}
	return false
}

// resourceSchemas builds native resource schema overrides and the recursive chain definition. On error it returns neither.
func resourceSchemas() (map[reflect.Type]*jsonschema.Schema, *jsonschema.Schema, error) {
	// 1. Set up the chain override and resource annotation so nested fields share a local definition.
	annotation := func(t native.ResourceType) map[string]any {
		return map[string]any{native.ResourceAnnotation: native.Resource{Type: t, Version: native.ResourceVersion}}
	}

	// Pointer inference reads the override's types, so preserve the chain's null and array forms here.
	chain := &jsonschema.Schema{Types: []string{"null", "array"}, Ref: "#/$defs/" + chainDefinition, Extra: annotation(native.ResourceChain)}
	types := map[reflect.Type]*jsonschema.Schema{reflect.TypeFor[native.Chain](): chain}
	options := &jsonschema.ForOptions{TypeSchemas: types}

	// 2. Infer media, reference and button shapes and mark where Core must prepare resources.
	for _, entry := range []struct {
		typ      reflect.Type
		resource native.ResourceType
	}{
		{reflect.TypeFor[native.MediaSource](), native.ResourceMedia},
		{reflect.TypeFor[native.ReferenceSegment](), native.ResourceReference},
		{reflect.TypeFor[native.ButtonsSegment](), native.ResourceButtons},
	} {
		schema, err := jsonschema.ForType(entry.typ, options)
		if err != nil {
			return nil, nil, err
		}
		schema.Extra = annotation(entry.resource)
		types[entry.typ] = schema
	}

	// 3. Define the type and value variants of recursive chain segments.
	var variants []*jsonschema.Schema
	for _, entry := range []struct {
		name string
		typ  reflect.Type
	}{
		{"text", reflect.TypeFor[native.TextSegment]()}, {"markdown", reflect.TypeFor[native.MarkdownSegment]()}, {"mention", reflect.TypeFor[native.MentionSegment]()},
		{"image", reflect.TypeFor[native.ImageSegment]()}, {"video", reflect.TypeFor[native.VideoSegment]()}, {"voice", reflect.TypeFor[native.VoiceSegment]()}, {"file", reflect.TypeFor[native.FileSegment]()},
		{"quote", reflect.TypeFor[native.ReferenceSegment]()}, {"forward", reflect.TypeFor[native.ForwardSegment]()}, {"buttons", reflect.TypeFor[native.ButtonsSegment]()}, {"extension", reflect.TypeFor[native.ExtensionSegment]()},
	} {
		body, err := jsonschema.ForType(entry.typ, options)
		if err != nil {
			return nil, nil, err
		}
		variants = append(variants, &jsonschema.Schema{Type: "object", Properties: map[string]*jsonschema.Schema{"type": {Type: "string", Enum: []any{entry.name}}, "value": body}, Required: []string{"type", "value"}, AdditionalProperties: &jsonschema.Schema{Not: &jsonschema.Schema{}}})
	}
	definition := &jsonschema.Schema{Types: []string{"null", "array"}, Items: &jsonschema.Schema{OneOf: variants}, Extra: annotation(native.ResourceChain)}
	return types, definition, nil
}
