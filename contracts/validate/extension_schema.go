package validate

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"slices"
	"strconv"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
)

// ExtensionSchema 保存不可变的扩展定义与可复用的结构校验器。
type ExtensionSchema struct {
	source    map[string]any
	ordinary  *jsonschema.Resolved
	locations map[string]*resourceLocation // 定义内的资源路径与引用关系，编译后只读。
}

// ResolveExtensionSchema 在注册时解析并校验扩展 Schema。
func ResolveExtensionSchema(name, raw string) (*ExtensionSchema, error) {
	// 1. 读取完整 Schema 对象并保留数值原文。
	source, err := extensionObject(raw, "schema_json")
	if err != nil {
		return nil, fmt.Errorf("parse adapter extension %q schema: %w", name, err)
	}

	// 2. 数值断言从未舍入的定义编译，结构与引用仍交给 jsonschema-go。
	numbers := newExactExtensionNumbers()
	projected, err := numbers.schema(source, "")
	if err != nil {
		return nil, fmt.Errorf("compile adapter extension %q schema: %w", name, err)
	}

	// 3. 预编译结构与引用，纯常规 Schema 保留可复用的校验器。
	var ordinary *jsonschema.Resolved
	if numbers.hasAssertions {
		_, err = resolveExtensionJSON(projected)
	} else {
		ordinary, err = resolveExtension([]byte(raw))
	}
	if err != nil {
		return nil, fmt.Errorf("resolve adapter extension %q schema: %w", name, err)
	}

	// 4. 基于已认可的引用语法检查环与资源路径，普通分支沿用共享校验器。
	locations, err := compileResourceLocations(source)
	if err != nil {
		return nil, fmt.Errorf("definition %q: %w", name, err)
	}
	return &ExtensionSchema{source: source, ordinary: ordinary, locations: locations}, nil
}

// ExtensionPayload 按冻结 Schema 校验完整的 JSON 对象。
func ExtensionPayload(schema *ExtensionSchema, raw string) error {
	// 1. 从完整对象读取数值原文，避免进入结构校验前发生舍入。
	payload, err := extensionObject(raw, "payload_json")
	if err != nil {
		return err
	}

	// 2. 能无损表达的类型化载荷直接使用共享结构校验器。
	if schema.ordinary != nil {
		ordinary, exact := ordinaryExtensionValue(payload)
		if exact {
			return schema.ordinary.Validate(ordinary)
		}
	}

	// 3. 对需要精确谓词的载荷，生成仅本次校验使用的数值编号视图。
	numbers := newExactExtensionNumbers()
	value, err := numbers.value(payload)
	if err != nil {
		return err
	}
	projected, err := numbers.schema(schema.source, "")
	if err != nil {
		return err
	}
	resolved, err := resolveExtensionJSON(projected)
	if err != nil {
		return err
	}
	return numbers.validationError(resolved.Validate(value))
}

// extensionObject 解码完整 JSON 对象并保留 json.Number 原文，拒绝其他顶层形状。
func extensionObject(raw, field string) (map[string]any, error) {
	if !IsJSONObject([]byte(raw)) {
		return nil, fmt.Errorf("extension %s is not a JSON object", field)
	}
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.UseNumber()
	var object map[string]any
	err := decoder.Decode(&object)
	return object, err
}

// resolveExtensionJSON 编码投影后的 Schema，再交给共享库解析引用和结构。
func resolveExtensionJSON(value map[string]any) (*jsonschema.Resolved, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	return resolveExtension(raw)
}

// resolveExtension 从 JSON 建立可复用的 Schema 校验器，保留解析与引用错误。
func resolveExtension(raw []byte) (*jsonschema.Resolved, error) {
	var schema jsonschema.Schema
	if err := json.Unmarshal(raw, &schema); err != nil {
		return nil, err
	}
	return schema.Resolve(nil)
}

// ordinaryExtensionValue 复制载荷并转换能无损表达的数值，返回是否可使用常规校验器。
func ordinaryExtensionValue(value any) (any, bool) {
	ordinary, err := mapExtensionValue(value, func(n json.Number) (any, error) {
		if signed, err := n.Int64(); err == nil {
			return signed, nil
		}
		if unsigned, err := strconv.ParseUint(n.String(), 10, 64); err == nil {
			return unsigned, nil
		}
		floating, err := n.Float64()
		if err == nil {
			if rational, ok := new(big.Rat).SetString(n.String()); ok && rational.Cmp(new(big.Rat).SetFloat64(floating)) == 0 {
				return floating, nil
			}
		}
		return nil, fmt.Errorf("number %s requires exact validation", n)
	})
	return ordinary, err == nil
}

// mapExtensionValue 递归复制 JSON 对象和数组，对数值应用指定转换，保留其余值。
func mapExtensionValue(value any, number func(json.Number) (any, error)) (any, error) {
	switch value := value.(type) {
	case json.Number:
		return number(value)
	case map[string]any:
		out := make(map[string]any, len(value))
		for key, entry := range value {
			converted, err := mapExtensionValue(entry, number)
			if err != nil {
				return nil, err
			}
			out[key] = converted
		}
		return out, nil
	case []any:
		out := make([]any, len(value))
		for index, entry := range value {
			converted, err := mapExtensionValue(entry, number)
			if err != nil {
				return nil, err
			}
			out[index] = converted
		}
		return out, nil
	default:
		return value, nil
	}
}

// exactExtensionNumbers 将相等有理数映射到相同的小整数。Schema 的精确数值谓词
// 由这些编号的枚举表达，数组唯一性、复合 const/enum、组合及引用仍由原校验器处理。
type exactExtensionNumbers struct {
	numberIDs     map[string]int64
	values        []*big.Rat
	payloadCount  int
	hasAssertions bool
	diagnostics   map[string]extensionRule
}

// newExactExtensionNumbers 创建本次校验独立的有理数编号与诊断表。
func newExactExtensionNumbers() *exactExtensionNumbers {
	return &exactExtensionNumbers{numberIDs: make(map[string]int64), diagnostics: make(map[string]extensionRule)}
}

// value 转换载荷中的数值并记录其编号范围；错误时保留已分配的编号。
func (n *exactExtensionNumbers) value(payload map[string]any) (any, error) {
	value, err := mapExtensionValue(payload, n.id)
	n.payloadCount = len(n.values)
	return value, err
}

// id 为相等有理数复用编号，为首次出现的数值追加 values 并登记 numberIDs。
func (n *exactExtensionNumbers) id(raw json.Number) (any, error) {
	value, err := extensionRational(raw)
	if err != nil {
		return nil, err
	}
	key := value.RatString()
	if id, ok := n.numberIDs[key]; ok {
		return id, nil
	}
	id := int64(len(n.values))
	n.numberIDs[key] = id
	n.values = append(n.values, value)
	return id, nil
}

// extensionRational 将 JSON 数值原文转为精确有理数，表示失败时保留原数值诊断。
func extensionRational(raw json.Number) (*big.Rat, error) {
	value, ok := new(big.Rat).SetString(raw.String())
	if !ok {
		return nil, fmt.Errorf("cannot represent extension number %s exactly", raw)
	}
	return value, nil
}

// schema 返回保留引用层次的 Schema 投影，同时在 n 中累积数值编号、断言及诊断位置。
// source 保持原值；错误时 n 可能已登记前面的数值和诊断。
func (n *exactExtensionNumbers) schema(source map[string]any, path string) (map[string]any, error) {
	// 1. 保留原子 Schema 的位置，使库继续使用原来的引用和分支语义。
	out := make(map[string]any, len(source)+1)
	for key, value := range source {
		var err error
		switch key {
		case "properties", "patternProperties", "definitions", "$defs", "dependencies", "dependentSchemas":
			if children, ok := value.(map[string]any); ok {
				projected := make(map[string]any, len(children))
				for name, child := range children {
					projected[name], err = n.subschema(child, path+"/"+key+"/"+schemaPointerPart(name))
					if err != nil {
						return nil, err
					}
				}
				value = projected
			}
		case "not", "if", "then", "else", "items", "prefixItems", "contains", "additionalItems", "additionalProperties", "propertyNames",
			"unevaluatedItems", "unevaluatedProperties", "contentSchema", "allOf", "anyOf", "oneOf":
			value, err = n.subschema(value, path+"/"+key)
		case "const", "enum":
			if raw, ok := value.(json.Number); ok && key == "const" {
				n.diagnostics[path+" const"] = extensionRule{path: path, condition: "const " + raw.String()}
			}
			value, err = mapExtensionValue(value, func(raw json.Number) (any, error) {
				n.hasAssertions = true
				return n.id(raw)
			})
		}
		if err != nil {
			return nil, err
		}
		out[key] = value
	}

	// 2. 将精确数值条件投影为编号枚举，其他 JSON 类型沿用现有规则。
	integerOnly := projectExtensionType(out)
	limits, err := n.limits(out)
	if err != nil {
		return nil, err
	}
	if n.payloadCount == 0 || (!integerOnly && len(limits) == 0) {
		return out, nil
	}
	allowed := make([]int64, 0, n.payloadCount)
	for id, value := range n.values[:n.payloadCount] {
		if (!integerOnly || value.IsInt()) && slices.IndexFunc(limits, func(limit extensionNumericLimit) bool { return !limit.allows(value) }) < 0 {
			allowed = append(allowed, int64(id))
		}
	}
	rules, _ := out["allOf"].([]any)
	var conditions []string
	if integerOnly {
		conditions = append(conditions, "type integer")
	}
	for _, limit := range limits {
		conditions = append(conditions, limit.keyword+" "+limit.spelling)
	}
	location := path + "/allOf/" + strconv.Itoa(len(rules)) + "/then"
	n.diagnostics[location+" enum"] = extensionRule{path: path, condition: strings.Join(conditions, ", ")}
	out["allOf"] = append(rules, map[string]any{
		"if":   map[string]any{"type": "integer"},
		"then": map[string]any{"enum": allowed},
	})
	return out, nil
}

// subschema 递归投影对象或数组中的子 Schema，保留布尔 Schema 等原子值。
func (n *exactExtensionNumbers) subschema(value any, path string) (any, error) {
	switch value := value.(type) {
	case map[string]any:
		return n.schema(value, path)
	case []any:
		projected := make([]any, len(value))
		for index, child := range value {
			var err error
			projected[index], err = n.subschema(child, path+"/"+strconv.Itoa(index))
			if err != nil {
				return nil, err
			}
		}
		return projected, nil
	default:
		return value, nil
	}
}

// projectExtensionType 将 schema 的 number 分支改为编号对应的 integer，并报告是否仍要求原值为整数。
// 其余字段保持原值；缺少类型断言时返回 false。
func projectExtensionType(schema map[string]any) bool {
	switch types := schema["type"].(type) {
	case string:
		if types == "number" {
			schema["type"] = "integer"
		}
		return types == "integer"
	case []any:
		var integer, number bool
		projected := make([]any, 0, len(types))
		for _, name := range types {
			switch name {
			case "integer":
				integer = true
			case "number":
				number = true
			default:
				projected = append(projected, name)
			}
		}
		if integer || number {
			projected = append(projected, "integer")
		}
		schema["type"] = projected
		return integer && !number
	default:
		return false
	}
}

type extensionNumericLimit struct {
	keyword  string
	spelling string
	value    *big.Rat
}

// limits 从 schema 移除并编译数值谓词，记录 n.hasAssertions；错误时可能已移除前面的谓词。
func (n *exactExtensionNumbers) limits(schema map[string]any) ([]extensionNumericLimit, error) {
	var limits []extensionNumericLimit
	for _, name := range []string{"minimum", "maximum", "exclusiveMinimum", "exclusiveMaximum", "multipleOf"} {
		raw, exists := schema[name]
		if !exists {
			continue
		}
		number, ok := raw.(json.Number)
		if !ok {
			return nil, fmt.Errorf("%s must be a number", name)
		}
		value, err := extensionRational(number)
		if err != nil {
			return nil, err
		}
		if name == "multipleOf" && value.Sign() <= 0 {
			return nil, fmt.Errorf("multipleOf must be positive")
		}
		limits = append(limits, extensionNumericLimit{keyword: name, spelling: number.String(), value: value})
		delete(schema, name)
	}
	n.hasAssertions = n.hasAssertions || len(limits) > 0
	return limits, nil
}

// allows 用原有理数执行本条已编译的数值谓词，保持边界与 multipleOf 精度。
func (l extensionNumericLimit) allows(value *big.Rat) bool {
	switch l.keyword {
	case "minimum":
		return value.Cmp(l.value) >= 0
	case "maximum":
		return value.Cmp(l.value) <= 0
	case "exclusiveMinimum":
		return value.Cmp(l.value) > 0
	case "exclusiveMaximum":
		return value.Cmp(l.value) < 0
	case "multipleOf":
		return new(big.Rat).Quo(value, l.value).IsInt()
	}
	return false
}

// schemaPointerPart 按 JSON Pointer 规则转义一个 Schema 路径片段。
func schemaPointerPart(value string) string {
	return strings.ReplaceAll(strings.ReplaceAll(value, "~", "~0"), "/", "~1")
}

type extensionRule struct {
	path, condition string
}

type extensionValidationError struct {
	message string
	cause   error
}

// Error 返回保留原断言与 Schema 位置的诊断。
func (e *extensionValidationError) Error() string { return e.message }

// Unwrap 保留库校验错误的完整原因链。
func (e *extensionValidationError) Unwrap() error { return e.cause }

// validationError 对外保留 Schema 位置与原断言，库的内部编号和载荷内容只留在原因链。
func (n *exactExtensionNumbers) validationError(cause error) error {
	if cause == nil {
		return nil
	}

	// 1. 从错误链找出校验位置与最内层错误，供后续定位规则。
	var path string
	leaf := cause
	for inner := errors.Unwrap(leaf); inner != nil; inner = errors.Unwrap(leaf) {
		context := strings.TrimSuffix(leaf.Error(), ": "+inner.Error())
		if schemaPath, ok := strings.CutPrefix(context, "validating "); ok {
			path = schemaPath
			if path == "root" {
				path = ""
			}
		}
		leaf = inner
	}

	// 2. 将底层校验信息转换为扩展 Schema 的诊断，并保留原始错误链。
	keyword, _, _ := strings.Cut(leaf.Error(), ":")
	var details string
	if rule, ok := n.diagnostics[path+" "+keyword]; ok {
		path, details = rule.path, "value violates "+rule.condition
	} else if strings.HasPrefix(leaf.Error(), "missing required properties") || strings.HasPrefix(leaf.Error(), "unexpected additional properties") {
		details = leaf.Error()
	} else {
		switch keyword {
		case "type", "const", "enum", "anyOf", "oneOf", "not", "contains", "uniqueItems", "pattern", "minLength", "maxLength", "minItems", "maxItems", "minProperties", "maxProperties":
			details = "value violates declared " + keyword
		default:
			details = "value violates extension schema"
		}
	}

	if path == "" {
		path = "root"
	}
	return &extensionValidationError{message: "validating " + path + ": " + details, cause: cause}
}
