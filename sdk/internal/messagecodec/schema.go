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

	// 1. 按 encoding/json 的字段规则投影嵌入字段，并保留 json.Number 的数字编码。
	types[reflect.TypeFor[json.Number]()] = &jsonschema.Schema{Type: "number"}
	projected, err := inferenceType(reflect.TypeFor[T](), make(map[reflect.Type]bool))
	if err != nil {
		return nil, err
	}

	// 2. 由推导库生成类型约束、必填字段和字段说明。
	schema, err := jsonschema.ForType(projected, &jsonschema.ForOptions{TypeSchemas: types})
	if err != nil {
		return nil, err
	}

	// 3. 按原始类型核对自定义编码，并校正 bytes、string 标签与 nil map。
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

// matchJSONEncoding 校正 schema 及其子节点的 JSON 类型；schema 须由 t 的 JSON 字段投影成功推导，出错时可能已部分更新。
func matchJSONEncoding(t reflect.Type, schema *jsonschema.Schema) error {
	// 1. 解开指针，保留库已支持的标准编码，拒绝无法推导的自定义编码。
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}

	if resourceType(t) || t == reflect.TypeFor[json.Number]() {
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

	// 2. 沿实际 JSON 字段与容器递归，校正编码后的类型。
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
		// nil map 与 nil slice 一样编码为 null。
		schema.Type = ""
		schema.Types = []string{"null", "object"}
		return matchJSONEncoding(t.Elem(), schema.AdditionalProperties)
	}
	return nil
}

// inferenceType 将结构体投影为 JSON 可见字段供库推导，保留字段标签和容器形状；类型环返回错误。
func inferenceType(t reflect.Type, active map[reflect.Type]bool) (reflect.Type, error) {
	// 1. 保留库认识的标准编码类型，并阻止递归类型无限展开。
	if resourceType(t) || t == reflect.TypeFor[time.Time]() || t == reflect.TypeFor[slog.Level]() {
		return t, nil
	}
	if active[t] {
		return nil, fmt.Errorf("cycle detected for type %v", t)
	}
	active[t] = true
	defer delete(active, t)

	// 2. 结构体使用实际 JSON 字段；容器递归保留元素和指针层次。
	switch t.Kind() {
	case reflect.Struct:
		fields := jsonFields(t)
		for i, field := range fields {
			projected, err := inferenceType(field.Type, active)
			if err != nil {
				return nil, fmt.Errorf("field %v.%s: %w", t, field.Name, err)
			}

			// 合成字段名只服务反射类型；JSON 名和说明保留在原标签中。
			fields[i] = reflect.StructField{Name: fmt.Sprintf("Field%d", i), Type: projected, Tag: field.Tag}
		}
		return reflect.StructOf(fields), nil
	case reflect.Pointer, reflect.Slice, reflect.Array, reflect.Map:
		element, err := inferenceType(t.Elem(), active)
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

// encodedStringSchema 将非 nil schema 替换为字符串 Schema，仅保留描述，并按需允许 null。
func encodedStringSchema(schema *jsonschema.Schema, nullable bool) {
	*schema = jsonschema.Schema{Type: "string", Description: schema.Description}
	if nullable {
		schema.Type = ""
		schema.Types = []string{"null", "string"}
	}
}

// referencesChain 检查 Schema 是否引用本地原生消息链定义；nil 表示没有引用。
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
