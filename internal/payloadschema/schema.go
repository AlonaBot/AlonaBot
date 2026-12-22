// Package payloadschema 通过同一套 JSON 规则从源码和运行时类型推导载荷 Schema。
package payloadschema

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"go/token"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/google/jsonschema-go/jsonschema"
)

const (
	draft = "https://json-schema.org/draft/2020-12/schema"
	// descriptionTag 是插件作者写字段说明的结构体标签，与 google/jsonschema-go 读取的标签同名。
	descriptionTag = "jsonschema"
	// enumTag 是插件作者写可选值的结构体标签，值以逗号分隔。
	enumTag = "enum"
)

// Type 保存当前类型的 JSON 属性，容器和字段保留类型身份以检查递归。
type Type[T comparable] struct {
	Package, Name, Codec string
	Kind                 reflect.Kind
	Bits                 int
	Element              T
	StringKey            bool
	MapKeyHasCodec       bool
	Fields               []Field[T]
}

// Field 保存字段的 Go 名、类型、标签、源码位置和提升规则。
type Field[T comparable] struct {
	Name               string
	Type               T
	Tag                reflect.StructTag
	Position           token.Pos
	Exported, Embedded bool
}

// Schema 保存载荷结构和 JSON 序列化时使用的精确整数端点。
type Schema struct {
	*jsonschema.Schema
	bounds map[*jsonschema.Schema][2]json.Number
}

// Infer 构造 Schema，并向 diagnostic 报告声明和字段错误。字段出错时保留其余字段的 Schema。
func Infer[T comparable](root T, position token.Pos, describe func(T) Type[T], diagnostic func(token.Pos, string)) *Schema {
	b := builder[T]{
		describe: describe, diagnostic: diagnostic,
		active: make(map[T]bool), bounds: make(map[*jsonschema.Schema][2]json.Number),
	}
	schema := b.schema(root, position)
	if schema == nil {
		return nil
	}
	schema.Schema = draft
	return &Schema{Schema: schema, bounds: b.bounds}
}

type builder[T comparable] struct {
	describe   func(T) Type[T]
	diagnostic func(token.Pos, string)
	active     map[T]bool
	bounds     map[*jsonschema.Schema][2]json.Number
}

// schema 根据类型的 JSON 表示构建 Schema，并在不可推导时报告声明位置。
func (b *builder[T]) schema(typ T, position token.Pos) *jsonschema.Schema {
	// 1. 固定编码的类型先于通用方法集检查。
	t := b.describe(typ)
	special := t
	if t.Kind == reflect.Pointer {
		special = b.describe(t.Element)
	}
	switch special.Package + "." + special.Name {
	case "encoding/json.RawMessage", "encoding/json/jsontext.Value":
		return &jsonschema.Schema{}
	case "time.Time":
		if t.Kind == reflect.Pointer {
			return &jsonschema.Schema{Types: []string{"string", "null"}, Format: "date-time"}
		}
		return &jsonschema.Schema{Type: "string", Format: "date-time"}
	}

	// 2. 拒绝自定义编码、递归和 json.Number。
	if t.Codec != "" {
		b.diagnostic(position, fmt.Sprintf("service type %v implements %s", typ, t.Codec))
		return nil
	}
	if b.active[typ] {
		b.diagnostic(position, fmt.Sprintf("recursive service type %v", typ))
		return nil
	}
	if t.Package == "encoding/json" && t.Name == "Number" {
		b.diagnostic(position, fmt.Sprintf("unsupported service type %v", typ))
		return nil
	}
	b.active[typ] = true
	defer delete(b.active, typ)

	// 3. 容器沿用元素的编码，整数端点按构建目标位宽确定。
	switch t.Kind {
	case reflect.String:
		return &jsonschema.Schema{Type: "string"}
	case reflect.Bool:
		return &jsonschema.Schema{Type: "boolean"}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		maximum := int64(^uint64(0) >> (65 - t.Bits))
		return b.integer(-maximum-1, uint64(maximum))
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return b.integer(0, ^uint64(0)>>(64-t.Bits))
	case reflect.Float32, reflect.Float64:
		return &jsonschema.Schema{Type: "number"}
	case reflect.Pointer:
		item := b.schema(t.Element, position)
		if item != nil && item.Type != "" {
			item.Types, item.Type = []string{item.Type, "null"}, ""
		}
		return item
	case reflect.Slice:
		if b.describe(t.Element).Kind == reflect.Uint8 {
			break
		}
		if item := b.schema(t.Element, position); item != nil {
			return &jsonschema.Schema{Types: []string{"array", "null"}, Items: item}
		}
		return nil
	case reflect.Map:
		if !t.StringKey {
			b.diagnostic(position, fmt.Sprintf("service map key must be string: %v", typ))
			return nil
		}
		if t.MapKeyHasCodec {
			b.diagnostic(position, fmt.Sprintf("service map key has custom codec: %v", typ))
			return nil
		}
		if item := b.schema(t.Element, position); item != nil {
			return &jsonschema.Schema{Types: []string{"object", "null"}, AdditionalProperties: item}
		}
		return nil
	case reflect.Struct:
		return b.structure(t.Fields)
	}
	b.diagnostic(position, fmt.Sprintf("unsupported service type %v", typ))
	return nil
}

// integer 为校验保存整数范围，并为序列化保留精确端点。
func (b *builder[T]) integer(minimum int64, maximum uint64) *jsonschema.Schema {
	lower, upper := float64(minimum), float64(maximum)
	schema := &jsonschema.Schema{Type: "integer", Minimum: &lower, Maximum: &upper}
	b.bounds[schema] = [2]json.Number{json.Number(strconv.FormatInt(minimum, 10)), json.Number(strconv.FormatUint(maximum, 10))}
	return schema
}

// structure 按声明顺序生成 JSON 字段，匿名指针提升的字段可省略。
func (b *builder[T]) structure(fields []Field[T]) *jsonschema.Schema {
	schema := &jsonschema.Schema{Type: "object", Properties: make(map[string]*jsonschema.Schema)}
	for _, field := range fields {
		// 1. 读取 JSON 字段名与可省略规则。
		t := b.describe(field.Type)
		indirect := t.Kind == reflect.Pointer
		if indirect {
			t = b.describe(t.Element)
		}
		promoted := field.Embedded && t.Kind == reflect.Struct
		tag := field.Tag.Get("json")
		if tag == "-" || !field.Exported && !promoted {
			continue
		}

		name, options, _ := strings.Cut(tag, ",")
		if strings.IndexFunc(name, func(r rune) bool {
			return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune("!#$%&()*+-./:;<=>?@[]^_{|}~ ", r)
		}) >= 0 {
			name = ""
		}
		opts := strings.Split(options, ",")
		if slices.Contains(opts, "string") && (t.Kind == reflect.Bool || t.Kind == reflect.String || t.Kind >= reflect.Int && t.Kind <= reflect.Float64) {
			b.diagnostic(field.Position, fmt.Sprintf("json string option is unsupported for service type %v", field.Type))
			continue
		}

		// 2. 展开未单独命名的匿名结构体。
		child := b.schema(field.Type, field.Position)
		if child == nil {
			continue
		}
		if promoted && name == "" {
			for _, key := range child.PropertyOrder {
				b.property(schema, key, child.Properties[key], field.Position)
			}
			if !indirect {
				schema.Required = append(schema.Required, child.Required...)
			}
			continue
		}

		// 3. 字段说明和可选值只作用于当前属性。
		if name == "" {
			name = field.Name
		}
		child.Description = field.Tag.Get(descriptionTag)
		if tag, ok := field.Tag.Lookup(enumTag); ok {
			values, err := enumValues(tag, t.Kind, t.Bits)
			if err != nil {
				b.diagnostic(field.Position, fmt.Sprintf("invalid enum for field %s: %v", field.Name, err))
				continue
			}
			child.Enum = values
		}
		b.property(schema, name, child, field.Position)
		if !slices.Contains(opts, "omitempty") && !slices.Contains(opts, "omitzero") {
			schema.Required = append(schema.Required, name)
		}
	}
	return schema
}

// enumValues 按字段位宽解析逗号分隔的标量，拒绝空项和 JSON 无法表示的非有限数。
func enumValues(tag string, kind reflect.Kind, bits int) ([]any, error) {
	var values []any
	for part := range strings.SplitSeq(tag, ",") {
		text := strings.TrimSpace(part)
		if text == "" {
			return nil, errors.New("empty enum value")
		}
		var value any
		var err error
		switch kind {
		case reflect.String:
			value = text
		case reflect.Bool:
			value, err = strconv.ParseBool(text)
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
			value, err = strconv.ParseInt(text, 10, bits)
		case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
			value, err = strconv.ParseUint(text, 10, bits)
		case reflect.Float32, reflect.Float64:
			var number float64
			number, err = strconv.ParseFloat(text, bits)
			if err == nil && (math.IsNaN(number) || math.IsInf(number, 0)) {
				return nil, fmt.Errorf("non-finite enum value %q", text)
			}
			value = number
			if bits == 32 {
				value = float32(number)
			}
		default:
			return nil, fmt.Errorf("unsupported enum type %s", kind)
		}
		if err != nil {
			return nil, err
		}
		values = append(values, value)
	}
	return values, nil
}

// property 保留声明顺序，并在名称冲突时保留第一个字段和诊断。
func (b *builder[T]) property(schema *jsonschema.Schema, name string, child *jsonschema.Schema, position token.Pos) {
	if _, exists := schema.Properties[name]; exists {
		b.diagnostic(position, "duplicate service JSON name "+strconv.Quote(name))
		return
	}
	schema.Properties[name] = child
	schema.PropertyOrder = append(schema.PropertyOrder, name)
}

// Marshal 排序所有对象键，并写出精确整数端点。
func Marshal(schema *Schema) ([]byte, error) {
	raw, err := json.Marshal(schema.Schema)
	if err != nil {
		return nil, fmt.Errorf("marshal service schema: %w", err)
	}

	var value map[string]any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&value); err != nil {
		return nil, fmt.Errorf("decode service schema: %w", err)
	}
	exactBounds(schema.Schema, value, schema.bounds)
	return json.Marshal(value)
}

// exactBounds 恢复规范 JSON 中的精确整数边界。
func exactBounds(schema *jsonschema.Schema, object map[string]any, bounds map[*jsonschema.Schema][2]json.Number) {
	if limits, ok := bounds[schema]; ok {
		object["minimum"], object["maximum"] = limits[0], limits[1]
	}
	if properties, ok := object["properties"].(map[string]any); ok {
		for key, child := range properties {
			if node, ok := child.(map[string]any); ok {
				exactBounds(schema.Properties[key], node, bounds)
			}
		}
	}
	if child, ok := object["items"].(map[string]any); ok {
		exactBounds(schema.Items, child, bounds)
	}
	if child, ok := object["additionalProperties"].(map[string]any); ok {
		exactBounds(schema.AdditionalProperties, child, bounds)
	}
}

// Reflect 从编译后的类型推导载荷 Schema，失败时返回汇总诊断。
func Reflect(typ reflect.Type) (*Schema, error) {
	var diagnostics []error
	schema := Infer(typ, token.NoPos, describeReflect, func(_ token.Pos, message string) {
		diagnostics = append(diagnostics, errors.New(message))
	})
	if err := errors.Join(diagnostics...); err != nil {
		return nil, err
	}
	return schema, nil
}

// describeReflect 从运行时类型读取共用推导器需要的类型信息。
func describeReflect(t reflect.Type) Type[reflect.Type] {
	out := Type[reflect.Type]{Package: t.PkgPath(), Name: t.Name(), Kind: t.Kind(), Codec: reflectCodec(t)}
	switch t.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64, reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr, reflect.Float32, reflect.Float64:
		out.Bits = t.Bits()
	case reflect.Map:
		out.StringKey = t.Key().Kind() == reflect.String
		out.MapKeyHasCodec = reflectCodec(t.Key()) != ""
		out.Element = t.Elem()
	case reflect.Pointer, reflect.Slice:
		out.Element = t.Elem()
	case reflect.Struct:
		for field := range t.Fields() {
			out.Fields = append(out.Fields, Field[reflect.Type]{Name: field.Name, Type: field.Type, Tag: field.Tag, Exported: field.IsExported(), Embedded: field.Anonymous})
		}
	}
	return out
}
