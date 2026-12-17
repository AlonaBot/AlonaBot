package messagecodec

import (
	"encoding"
	"encoding/json"
	"fmt"
	"log/slog"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
)

// Schema derives the schema for a payload's Go JSON representation. It reports unsupported or recursive Go types.
func Schema[T any]() (*jsonschema.Schema, error) {
	return inferSchema[T](false)
}

// ResultSchema derives an action result schema without assuming the structure
// of json.RawMessage fields supplied by the platform. It accepts json.Number
// represented as a JSON number or a quoted numeric value. Unknown custom
// codecs still fail because their wire representations cannot be inferred.
func ResultSchema[T any]() (*jsonschema.Schema, error) {
	return inferSchema[T](true)
}

// inferSchema matches JSON-visible fields to their wire representation.
// When result is true it allows opaque response JSON; inputs keep schema
// checks so resource-bearing fields cannot be hidden in arbitrary data.
func inferSchema[T any](result bool) (*jsonschema.Schema, error) {
	types, chain, err := resourceSchemas()
	if err != nil {
		return nil, err
	}

	// 1. Project fields as encoding/json sees them. Preserve json.Number as a JSON number.
	types[reflect.TypeFor[json.Number]()] = &jsonschema.Schema{Type: "number"}
	if result {
		types[reflect.TypeFor[json.RawMessage]()] = &jsonschema.Schema{}
		// encoding/json accepts both JSON numbers and quoted numeric identifiers.
		types[reflect.TypeFor[json.Number]()] = &jsonschema.Schema{Types: []string{"number", "string"}}
	}
	projected, err := inferenceType(reflect.TypeFor[T](), make(map[reflect.Type]bool), result)
	if err != nil {
		return nil, err
	}

	// 2. Infer value constraints, required properties and field descriptions from the projected types.
	schema, err := jsonschema.ForType(projected, &jsonschema.ForOptions{TypeSchemas: types})
	if err != nil {
		return nil, err
	}

	// 3. Match wire encodings to the original Go types and add the chain definition if the schema references it.
	if err := matchJSONEncoding(reflect.TypeFor[T](), schema); err != nil {
		return nil, err
	}
	if referencesChain(schema) {
		if schema.Defs == nil {
			schema.Defs = make(map[string]*jsonschema.Schema)
		}
		schema.Defs[chainDefinition] = chain
	}
	return schema, nil
}

// matchJSONEncoding adjusts schema and its descendants to match t's encoding. Pass the inferred schema for t's projection. An error may leave some nodes updated.
func matchJSONEncoding(t reflect.Type, schema *jsonschema.Schema) error {
	// 1. Resolve pointers and identify types with known encodings. Reject custom encodings the schema cannot infer.
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}

	if resourceType(t) || t == reflect.TypeFor[json.Number]() || t == reflect.TypeFor[json.RawMessage]() {
		return nil
	}

	// The inference library already handles the JSON encodings of time.Time and slog.Level.
	if t == reflect.TypeFor[time.Time]() || t == reflect.TypeFor[slog.Level]() {
		return nil
	}

	for _, encoder := range []reflect.Type{reflect.TypeFor[json.Marshaler](), reflect.TypeFor[encoding.TextMarshaler]()} {
		if t.Implements(encoder) || reflect.PointerTo(t).Implements(encoder) {
			return fmt.Errorf("cannot infer JSON encoding for %v implementing %v", t, encoder)
		}
	}

	// 2. Walk JSON fields and container elements to correct their encoded types.
	switch t.Kind() {
	case reflect.Struct:
		for _, field := range jsonFields(t) {
			name, options, _ := strings.Cut(field.Tag.Get("json"), ",")
			property := schema.Properties[name]
			if err := matchJSONEncoding(field.Type, property); err != nil {
				return fmt.Errorf("field %v.%s: %w", t, field.Name, err)
			}

			quoted := field.Type
			if quoted.Name() == "" && quoted.Kind() == reflect.Pointer {
				quoted = quoted.Elem()
			}
			if slices.Contains(strings.Split(options, ","), "string") {
				switch quoted.Kind() {
				case reflect.Bool, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
					reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr,
					reflect.Float32, reflect.Float64, reflect.String:
					encodedStringSchema(property, field.Type.Kind() == reflect.Pointer)
				}
			}
		}
	case reflect.Slice, reflect.Array:
		if err := matchJSONEncoding(t.Elem(), schema.Items); err != nil {
			return err
		}
		if t.Kind() == reflect.Slice && t.Elem().Kind() == reflect.Uint8 {
			encodedStringSchema(schema, true)
		}
	case reflect.Map:
		// A nil map encodes as null, like a nil slice.
		schema.Type = ""
		schema.Types = []string{"null", "object"}
		return matchJSONEncoding(t.Elem(), schema.AdditionalProperties)
	}
	return nil
}

// inferenceType projects structs to JSON-visible fields and keeps their tags and container shapes. It reports a cycle in the active type path.
func inferenceType(t reflect.Type, active map[reflect.Type]bool, result bool) (reflect.Type, error) {
	// 1. Keep types whose encodings are already known and detect cycles before traversing other types.
	if t == reflect.TypeFor[json.RawMessage]() {
		if !result {
			return nil, fmt.Errorf("opaque JSON is only supported in platform action results")
		}
		return t, nil
	}
	if resourceType(t) || t == reflect.TypeFor[time.Time]() || t == reflect.TypeFor[slog.Level]() {
		return t, nil
	}
	if active[t] {
		return nil, fmt.Errorf("cycle detected for type %v", t)
	}
	active[t] = true
	defer delete(active, t)

	// 2. Project the visible fields and preserve each pointer and container around its projected element type.
	switch t.Kind() {
	case reflect.Struct:
		fields := jsonFields(t)
		for i, field := range fields {
			projected, err := inferenceType(field.Type, active, result)
			if err != nil {
				return nil, fmt.Errorf("field %v.%s: %w", t, field.Name, err)
			}

			// Synthetic Go names are needed only for reflection. The tags retain the original JSON names and descriptions.
			fields[i] = reflect.StructField{Name: fmt.Sprintf("Field%d", i), Type: projected, Tag: field.Tag}
		}
		return reflect.StructOf(fields), nil
	case reflect.Pointer, reflect.Slice, reflect.Array, reflect.Map:
		element, err := inferenceType(t.Elem(), active, result)
		if err != nil {
			return nil, err
		}
		switch t.Kind() {
		case reflect.Pointer:
			return reflect.PointerTo(element), nil
		case reflect.Slice:
			return reflect.SliceOf(element), nil
		case reflect.Array:
			return reflect.ArrayOf(t.Len(), element), nil
		case reflect.Map:
			return reflect.MapOf(t.Key(), element), nil
		}
	}
	return t, nil
}

// encodedStringSchema replaces a non-nil schema with a string schema, keeping its description and allowing null when requested.
func encodedStringSchema(schema *jsonschema.Schema, nullable bool) {
	*schema = jsonschema.Schema{Type: "string", Description: schema.Description}
	if nullable {
		schema.Type = ""
		schema.Types = []string{"null", "string"}
	}
}

// referencesChain reports whether schema or its descendants reference the local native chain definition. Nil has no reference.
func referencesChain(schema *jsonschema.Schema) bool {
	if schema == nil {
		return false
	}
	if schema.Ref == "#/$defs/"+chainDefinition {
		return true
	}
	for _, property := range schema.Properties {
		if referencesChain(property) {
			return true
		}
	}
	for _, definition := range schema.Defs {
		if referencesChain(definition) {
			return true
		}
	}
	return referencesChain(schema.Items) || referencesChain(schema.AdditionalProperties)
}
