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

	"github.com/AlonaBot/AlonaBot/internal/shared/payloadschema"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/google/jsonschema-go/jsonschema"
)

// CheckToolJSONFields rejects input tags that override exact field-name matching.
func CheckToolJSONFields[T any]() error {
	return checkToolJSONFields(reflect.TypeFor[T](), make(map[reflect.Type]bool))
}

// checkToolJSONFields walks exported and embedded fields. seen records visited types so recursive types terminate.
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

// toolJSONLegacyCaseFold matches case folding that the legacy decoder can recover after a comma inside an invalid quote.
var toolJSONLegacyCaseFold = regexp.MustCompile(`,case:ignore(?:[^\pL\pN_]|$)`)

// toolJSONTagTokens keeps quoted text together so commas in field names or format strings do not split options.
var toolJSONTagTokens = regexp.MustCompile(`'(?:\\.|[^'\\])*'|"(?:\\.|[^"\\])*"|[\pL\pN_]+|[,:]`)

// toolJSONCaseFold identifies options that enable folded matching, including quoted and escaped forms.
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

// toolJSONTagWord unquotes an option name or value, returning the original token if unquoting fails.
func toolJSONTagWord(token string) string {
	if strings.HasPrefix(token, "'") {
		token = "\"" + token[1:len(token)-1] + "\""
	}
	if word, err := strconv.Unquote(token); err == nil {
		return word
	}
	return token
}

// DecodeToolJSON rejects duplicate keys at any depth, validates the schema and decodes exact field names into a non-nil destination pointer.
// Schema errors leave destination unchanged. A field decoding error may leave it partially updated.
func DecodeToolJSON(schema *jsonschema.Resolved, raw []byte, destination any) error {
	// 1. Decode a validation copy with strict object keys. Compare names after unescaping.
	var value any
	if err := jsonv2.Unmarshal(raw, &value); err != nil {
		return fmt.Errorf("decode tool JSON: %w", err)
	}
	if err := schema.Validate(value); err != nil {
		return fmt.Errorf("validate tool JSON schema: %w", err)
	}

	// 2. Decode into the caller's value with exact field matching. Registration excludes tags that can override it, and the schema governs extra properties.
	if err := jsonv2.Unmarshal(raw, destination, json.DefaultOptionsV1(), jsonv2.MatchCaseInsensitiveNames(false)); err != nil {
		return fmt.Errorf("decode tool JSON fields: %w", err)
	}
	return nil
}

// JSONType derives the wire schema identity and version for a named non-generic value type.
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

// SchemaID resolves the entry package's schema to a generated main key if present. Tests can retain the import-path key, and imported type identities are unchanged.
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

// ResolveSchema compiles a local validator from a generated tool or service schema.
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

// ResolveCallSchema compiles the caller's validator, deriving a missing schema only for an ordinary Go build.
func ResolveCallSchema[T any](schemas map[string][]byte, id string, inferSchemas bool) (*jsonschema.Resolved, error) {
	if _, found := schemas[id]; !found && inferSchemas {
		raw, err := InferPayloadSchema(reflect.TypeFor[T](), false)
		if err != nil {
			return nil, err
		}
		schemas = map[string][]byte{id: raw}
	}
	return ResolveSchema(schemas, id)
}

// ValidateJSON checks decoded JSON against schema. It uses standard numeric decoding because the validator treats json.Number as a string.
func ValidateJSON(schema *jsonschema.Resolved, data []byte) error {
	var value any
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	return schema.Validate(value)
}

// InferPayloadSchema encodes the compiled type with the generator's schema rules.
func InferPayloadSchema(typ reflect.Type, object bool) ([]byte, error) {
	schema, err := payloadschema.Reflect(typ)
	if err != nil {
		return nil, fmt.Errorf("infer schema for %v: %w", typ, err)
	}
	if object && schema.Type != "object" && !slices.Contains(schema.Types, "object") {
		return nil, fmt.Errorf("type %v must encode a JSON object", typ)
	}
	raw, err := payloadschema.Marshal(schema)
	if err != nil {
		return nil, fmt.Errorf("encode schema for %v: %w", typ, err)
	}
	return raw, nil
}
