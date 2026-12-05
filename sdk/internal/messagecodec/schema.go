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

// Schema 推导与 Go JSON 编码一致的载荷形状。
func Schema[T any]() (*jsonschema.Schema, error) {
	types, chain, err := resourceSchemas()
	if err != nil {
		return nil, err
	}
	schema, err := jsonschema.For[T](&jsonschema.ForOptions{TypeSchemas: types})
	if err != nil {
		return nil, err
	}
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

// matchJSONEncoding 补齐推导库未处理的 JSON 编码规则；schema 已由同一类型成功推导。
func matchJSONEncoding(t reflect.Type, schema *jsonschema.Schema) error {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if resourceType(t) {
		return nil
	}
	// 推导库已为这两个标准类型提供与其自定义编码一致的 Schema。
	if t == reflect.TypeFor[time.Time]() || t == reflect.TypeFor[slog.Level]() {
		return nil
	}
	for _, encoder := range []reflect.Type{reflect.TypeFor[json.Marshaler](), reflect.TypeFor[encoding.TextMarshaler]()} {
		if t.Implements(encoder) || reflect.PointerTo(t).Implements(encoder) {
			return fmt.Errorf("cannot infer JSON encoding for %v implementing %v", t, encoder)
		}
	}
	switch t.Kind() {
	case reflect.Struct:
		for _, field := range reflect.VisibleFields(t) {
			if field.Anonymous || !field.IsExported() || field.Tag.Get("json") == "-" {
				continue
			}
			name, options, _ := strings.Cut(field.Tag.Get("json"), ",")
			if name == "" {
				name = field.Name
			}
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
		// nil map 与 nil slice 一样编码为 null。
		schema.Type = ""
		schema.Types = []string{"null", "object"}
		return matchJSONEncoding(t.Elem(), schema.AdditionalProperties)
	}
	return nil
}

func encodedStringSchema(schema *jsonschema.Schema, nullable bool) {
	*schema = jsonschema.Schema{Type: "string", Description: schema.Description}
	if nullable {
		schema.Type = ""
		schema.Types = []string{"null", "string"}
	}
}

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
