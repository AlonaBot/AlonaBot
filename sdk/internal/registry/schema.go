package registry

import (
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/google/jsonschema-go/jsonschema"
)

// CheckToolJSONFields 拒绝会覆盖精确匹配规则的工具输入字段标签。
func CheckToolJSONFields[T any]() error {
	return checkToolJSONFields(reflect.TypeFor[T](), make(map[reflect.Type]bool))
}

// checkToolJSONFields 递归检查已导出及匿名字段，seen 记录已检查的 Go 类型。
func checkToolJSONFields(typ reflect.Type, seen map[reflect.Type]bool) error {
	if seen[typ] {
		return nil
	}
	seen[typ] = true

	switch typ.Kind() {
	case reflect.Pointer, reflect.Array, reflect.Slice, reflect.Map:
		return checkToolJSONFields(typ.Elem(), seen)
	case reflect.Struct:
		for field := range typ.Fields() {
			tag := field.Tag.Get("json")
			if tag == "-" || !field.IsExported() && !field.Anonymous {
				continue
			}
			if toolJSONCaseFold(tag) {
				return fmt.Errorf("tool input field %s.%s must use exact JSON name matching", typ, field.Name)
			}
			if err := checkToolJSONFields(field.Type, seen); err != nil {
				return err
			}
		}
	}
	return nil
}

// toolJSONLegacyCaseFold 匹配旧解码器在非法引用内按逗号恢复后仍会读取的折叠选项。
var toolJSONLegacyCaseFold = regexp.MustCompile(`,case:ignore(?:[^\pL\pN_]|$)`)

// toolJSONTagTokens 保留引用内容为单个词元，避免把字段名或 format 字符串里的逗号当成选项分隔符。
var toolJSONTagTokens = regexp.MustCompile(`'(?:\\.|[^'\\])*'|"(?:\\.|[^"\\])*"|[\pL\pN_]+|[,:]`)

// toolJSONCaseFold 识别会覆盖精确匹配的选项，包括引用和转义形式。
func toolJSONCaseFold(tag string) bool {
	if toolJSONLegacyCaseFold.MatchString(tag) {
		return true
	}
	tokens := toolJSONTagTokens.FindAllString(tag, -1)
	comma := slices.Index(tokens, ",")
	if comma < 0 {
		return false
	}
	for index := comma + 1; index < len(tokens); index++ {
		word := toolJSONTagWord(tokens[index])
		if tokens[index-1] == "," && word == "case:ignore" {
			return true
		}
		if word == "case" && index+2 < len(tokens) && tokens[index+1] == ":" && toolJSONTagWord(tokens[index+2]) == "ignore" {
			return true
		}
	}
	return false
}

// toolJSONTagWord 还原被引用的选项名或值，保留无法解引用的词元。
func toolJSONTagWord(token string) string {
	if strings.HasPrefix(token, "'") {
		token = "\"" + token[1:len(token)-1] + "\""
	}
	if word, err := strconv.Unquote(token); err == nil {
		return word
	}
	return token
}

// DecodeToolJSON 先拒绝任何层级的重复键，再校验 Schema 并按精确字段名解码到非 nil 指针。
// Schema 校验失败时保留 destination，字段解码失败时 destination 可能已部分写入。
func DecodeToolJSON(schema *jsonschema.Resolved, raw []byte, destination any) error {
	// 1. 严格解码校验副本，JSON 对象键以解转义后的名称比较。
	var value any
	if err := jsonv2.Unmarshal(raw, &value); err != nil {
		return fmt.Errorf("decode tool JSON: %w", err)
	}
	if err := schema.Validate(value); err != nil {
		return fmt.Errorf("validate tool JSON schema: %w", err)
	}

	// 2. 注册已排除折叠选项；保留空结构体兼容性，由 Schema 决定额外属性。
	if err := jsonv2.Unmarshal(raw, destination, json.DefaultOptionsV1(), jsonv2.MatchCaseInsensitiveNames(false)); err != nil {
		return fmt.Errorf("decode tool JSON fields: %w", err)
	}
	return nil
}

// JSONType 推导具名 JSON 类型的协议身份与版本。
func JSONType[T any]() (string, uint32, error) {
	typ := reflect.TypeFor[T]()
	if typ.PkgPath() == "" || typ.Name() == "" || strings.Contains(typ.Name(), "[") {
		return "", 0, &errcode.Error{Code: errcode.InvalidArgument, Message: fmt.Sprintf("JSON type must be a named non-generic value type: %s", typ)}
	}
	version := uint32(1)
	if value, ok := any(*new(T)).(interface{ SchemaVersion() uint32 }); ok {
		version = value.SchemaVersion()
	}
	id := typ.PkgPath() + "." + typ.Name()
	return id, version, nil
}

// SchemaID 仅将 NewPlugin 调用包的类型对齐到 main 生成键；go test 中该包保留导入路径，导入类型的身份保持完整。
func SchemaID(schemas map[string][]byte, entryPackage, id string) string {
	if _, ok := schemas[id]; ok {
		return id
	}
	if dot := strings.LastIndexByte(id, '.'); dot >= 0 && id[:dot] == entryPackage {
		mainID := "main" + id[dot:]
		if _, ok := schemas[mainID]; ok {
			return mainID
		}
	}
	return id
}

// ResolveSchema 读取工具或服务的生成资源并编译本地校验器。
func ResolveSchema(schemas map[string][]byte, id string) (*jsonschema.Resolved, error) {
	raw, ok := schemas[id]
	if !ok {
		return nil, fmt.Errorf("schema for %s is not generated; run alonabot build", id)
	}
	schema := &jsonschema.Schema{}
	if err := json.Unmarshal(raw, schema); err != nil {
		return nil, fmt.Errorf("decode schema for %s: %w", id, err)
	}
	resolved, err := schema.Resolve(nil)
	if err != nil {
		return nil, fmt.Errorf("resolve schema for %s: %w", id, err)
	}
	return resolved, nil
}

// ValidateJSON 解码校验副本；jsonschema-go 将 json.Number 识别为 string。
func ValidateJSON(schema *jsonschema.Resolved, data []byte) error {
	var value any
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	return schema.Validate(value)
}
