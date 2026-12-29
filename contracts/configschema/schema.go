// Package configschema 解析并检查组件的手写配置声明。
//
// Schema 保留 JSON 键顺序与数字原文，供生成器、SDK 和 Core 共用。
// Parse 检查声明，Canonical 与 Hash 提供构建和 REGISTER 使用的规范内容及摘要。
// Complete 与 Validate 提供显式编辑时的补值和校验。
// Correct 按声明补值并校正完整配置，返回校正记录；未知键保留。
// SecretPaths 与 CheckI18n 分别提供秘密字段路径与翻译核对。
// ExampleImages 汇总已检查的回复示例所引用的包内图片。
//
// # 包的组成
//
// schema.go 保留原始有序文档，declaration.go 解码字段、模板与滑块。
// prepare.go、value.go 与 correct.go 负责补值、校验与修正，profile.go 与 reload.go 处理覆盖和重载。
// example.go、example_image.go、i18n.go、options.go 与 message_filter.go 检查示例、翻译、选项来源与消息过滤。
//
// 配置格式见 https://alonabot.github.io/docs/reference/config-schema。
package configschema

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"slices"
)

// FieldType 标识配置声明支持的字段类型。
type FieldType string

const (
	// TypeString 表示 string 字段。
	TypeString FieldType = "string"
	// TypeText 表示 text 字段。
	TypeText FieldType = "text"
	// TypeDate 表示 date 字段。
	TypeDate FieldType = "date"
	// TypeTime 表示 time 字段。
	TypeTime FieldType = "time"
	// TypeDateTime 表示 datetime 字段。
	TypeDateTime FieldType = "datetime"
	// TypeInt 表示 int 字段。
	TypeInt FieldType = "int"
	// TypeFloat 表示 float 字段。
	TypeFloat FieldType = "float"
	// TypeBool 表示 bool 字段。
	TypeBool FieldType = "bool"
	// TypeObject 表示 object 字段。
	TypeObject FieldType = "object"
	// TypeList 表示 list 字段。
	TypeList FieldType = "list"
	// TypeDict 表示 dict 字段。
	TypeDict FieldType = "dict"
	// TypeTemplate 表示 template 字段。
	TypeTemplate FieldType = "template"
	// TypeTemplateList 表示 template_list 字段。
	TypeTemplateList FieldType = "template_list"
)

// Schema 保存已检查的配置声明；所有字段均由 Parse 初始化。
type Schema struct {
	root      orderedObject
	fields    []*Field
	canonical []byte
}

// Problem 定位 schema 中的一项错误，Message 使用英文。
type Problem struct {
	Path    string // 点分隔的 schema 路径；根节点为 $。
	Message string
}

// Field 保存字段声明及其规范化的回复示例。
type Field struct {
	Examples    []Example
	name        string
	declaration fieldDeclaration
	rangeSlider bool
	items       []*Field
	templates   []schemaTemplate
}

type schemaTemplate struct {
	name        string
	declaration templateDeclaration
	items       []*Field
}

// Parse 检查配置声明；有错误时返回 nil 和带 schema 路径的问题列表。
func Parse(raw []byte) (*Schema, []Problem) {
	// 1. 有序解码，拒绝重复键和尾随内容，避免摘要与字段解释不一致。
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	value, problem := readValue(decoder, "")
	if problem != nil {
		if problem.Path == "" {
			problem.Path = "$"
		}
		return nil, []Problem{*problem}
	}
	if _, err := decoder.Token(); err != io.EOF {
		return nil, []Problem{{"$", "expected exactly one JSON document"}}
	}
	root, ok := value.(orderedObject)
	if !ok {
		return nil, []Problem{{"$", "expected a JSON object"}}
	}
	schema := &Schema{root: root}
	var problems []Problem

	// 2. 先建立同层字段，再核对条件、默认值和模板引用。
	schema.fields = parseFields(root, "", &problems)
	if len(problems) == 0 {
		checkProfileFields(schema.fields, "", true, false, &problems)
		checkFields(schema.fields, "", &problems)
		schema.checkExamples(schema.fields, "", &problems)
	}
	if len(problems) != 0 {
		return nil, problems
	}
	schema.canonical = appendCanonical(nil, root)
	return schema, nil
}

// Canonical 返回保留键顺序与数字原文的紧凑 JSON 副本。
func (s *Schema) Canonical() []byte { return bytes.Clone(s.canonical) }

// Hash 返回 Canonical 的 SHA-256，供 REGISTER 的 config_schema_hash 使用。
func (s *Schema) Hash() []byte {
	sum := sha256.Sum256(s.canonical)
	return sum[:]
}

type property struct {
	name  string
	value any
}
type orderedObject []property

// get 按键读取保序对象中的属性，缺失时返回 nil。
func (o orderedObject) get(name string) any {
	for _, p := range o {
		if p.name == name {
			return p.value
		}
	}
	return nil
}

// has 报告保序对象是否声明指定属性，显式 null 也算存在。
func (o orderedObject) has(name string) bool {
	for _, p := range o {
		if p.name == name {
			return true
		}
	}
	return false
}

// readValue 从 JSON token 流读取一个值，保留对象键的声明顺序。
func readValue(decoder *json.Decoder, path string) (any, *Problem) {
	token, err := decoder.Token()
	if err != nil {
		return nil, &Problem{path, "invalid JSON"}
	}

	switch token {
	case json.Delim('{'):
		object := orderedObject{}
		for decoder.More() {
			key, err := decoder.Token()
			if err != nil {
				return nil, &Problem{path, "invalid object key"}
			}
			name := key.(string) // Decoder 已检查对象的键必须是字符串。
			if object.has(name) {
				return nil, &Problem{joinPath(path, name), "duplicate key"}
			}

			value, problem := readValue(decoder, joinPath(path, name))
			if problem != nil {
				return nil, problem
			}
			object = append(object, property{name, value})
		}

		if _, err := decoder.Token(); err != nil {
			return nil, &Problem{path, "invalid object"}
		}
		return object, nil
	case json.Delim('['):
		values := []any{}
		for decoder.More() {
			value, err := readValue(decoder, fmt.Sprintf("%s[%d]", path, len(values)))
			if err != nil {
				return nil, err
			}
			values = append(values, value)
		}

		if _, err := decoder.Token(); err != nil {
			return nil, &Problem{path, "invalid array"}
		}
		return values, nil
	default:
		return token, nil
	}
}

// appendCanonical 递归将保序值编码到目标字节切片。
func appendCanonical(dst []byte, value any) []byte {
	switch value := value.(type) {
	case orderedObject:
		dst = append(dst, '{')
		for i, p := range value {
			if i != 0 {
				dst = append(dst, ',')
			}
			dst = appendCanonical(dst, p.name)
			dst = append(dst, ':')
			dst = appendCanonical(dst, p.value)
		}
		return append(dst, '}')
	case []any:
		dst = append(dst, '[')
		for i, child := range value {
			if i != 0 {
				dst = append(dst, ',')
			}
			dst = appendCanonical(dst, child)
		}
		return append(dst, ']')
	default:
		raw, _ := json.Marshal(value) // 解析器只产生 JSON 标量，编码不会失败。
		return append(dst, raw...)
	}
}

// joinPath 拼接父路径和字段键，根字段直接使用键名。
func joinPath(path, name string) string {
	if path == "" {
		return name
	}
	return path + "." + name
}

// validKey 检查 Schema 键是否由规则允许的 ASCII 字符组成且非空。
func validKey(key string) bool {
	if key == "" {
		return false
	}
	for _, c := range key {
		switch {
		case c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-':
		default:
			return false
		}
	}
	return true
}

// SecretPaths 返回配置中的 secret 路径模式；* 匹配任意数组下标，模板键占一段。
func (s *Schema) SecretPaths() [][]string {
	var paths [][]string
	secretPaths(s.fields, nil, &paths)
	return paths
}

// secretPaths 递归收集对象字段和模板字段的秘密属性路径。
func secretPaths(fields []*Field, parent []string, paths *[][]string) {
	for _, f := range fields {
		path := append(append([]string(nil), parent...), f.name)
		if f.declaration.Secret {
			*paths = append(*paths, path)
		}
		switch f.declaration.Type {
		case TypeObject:
			secretPaths(f.items, path, paths)
		case TypeList:
			secretPaths(f.items, append(path, "*"), paths)
		case TypeTemplate, TypeTemplateList:
			if f.declaration.Type == TypeTemplateList {
				path = append(path, "*")
			}
			for _, template := range f.templates {
				secretPaths(template.items, append(path, template.name), paths)
			}
		}
	}
}

// Name 返回声明中的字段键。
func (f *Field) Name() string { return f.name }

// Type 返回声明的配置字段类型。
func (f *Field) Type() FieldType { return f.declaration.Type }

// Profile 报告字段是否声明允许按配置文件覆盖。
func (f *Field) Profile() bool { return f.declaration.Profile != nil && *f.declaration.Profile }

// Fields 按声明顺序返回根层字段的副本。
func (s *Schema) Fields() []*Field { return copyFields(s.fields) }

// Items 按声明顺序返回子字段的副本。
// 标量列表返回 nil，声明了空 items 的对象列表返回非 nil 的空切片。
func (f *Field) Items() []*Field {
	return copyFields(f.items)
}

// TemplateItems 按声明顺序返回指定模板的子字段副本。
func (f *Field) TemplateItems(key string) []*Field {
	for _, t := range f.templates {
		if t.name == key {
			return copyFields(t.items)
		}
	}
	return nil
}

// RangeSlider 报告数值字段是否表示区间。
func (f *Field) RangeSlider() bool { return f.rangeSlider }

// copyFields 隔离可写的字段和示例，私有的子声明在读取下一层时再复制。
func copyFields(fields []*Field) []*Field {
	if fields == nil {
		return nil
	}
	result := make([]*Field, len(fields))
	for i, field := range fields {
		clone := *field
		clone.Examples = slices.Clone(field.Examples)
		for j := range clone.Examples {
			example := &clone.Examples[j]
			example.Reply = slices.Clone(example.Reply)
			example.Condition = maps.Clone(example.Condition)
			for key, value := range example.Condition {
				example.Condition[key] = bytes.Clone(value)
			}
		}
		result[i] = &clone
	}
	return result
}
