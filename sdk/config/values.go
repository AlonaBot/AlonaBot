package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/big"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/AlonaBot/AlonaBot/contracts/configschema"
	"github.com/AlonaBot/AlonaBot/sdk/internal/dbhook"
)

const (
	valueStringType       = "string"
	valueTextType         = "text"
	valueIntType          = "int"
	valueFloatType        = "float"
	valueIntRangeType     = "int range"
	valueFloatRangeType   = "float range"
	valueDateType         = "date"
	valueTimeType         = "time"
	valueDateTimeType     = "datetime"
	valueBoolType         = "bool"
	valueObjectType       = "object"
	valueListType         = "list"
	valueStringsType      = "list of strings"
	valueObjectsType      = "list of objects"
	valueDictType         = "dict"
	valueTemplateType     = "template"
	valueTemplateListType = "template_list"
)

// valueView embeds the deferred resolver methods that let a subplugin read its prepared configuration.
type valueView = dbhook.ConfigView[Values]

// Values provides read-only access to prepared configuration. Reads may run
// concurrently. Collections returned by accessors can be edited independently.
// Reading an undeclared key or using the wrong accessor panics with its dotted path.
type Values struct {
	valueView
	fields       map[string]valueEntry
	path         string
	templateKey  string       // Empty for ordinary objects or unselected templates.
	source       *valueSource // Root document used to apply overrides from nested views.
	declarations map[string]valueDeclaration
}

type valueSource struct {
	schema *configschema.Schema
	raw    json.RawMessage
}

// Template holds the selected template key and a read-only view of its fields. Key is empty when no template is selected.
// Reading fields from an unselected template panics.
type Template struct{ Values }

type valueEntry struct {
	typ   string
	value any
}

type valueDeclaration struct {
	Slider struct {
		Range bool `json:"range"`
	} `json:"slider"`
	Type      string                      `json:"type"`
	Items     map[string]valueDeclaration `json:"items"`
	Templates map[string]struct {
		Items map[string]valueDeclaration `json:"items"`
	} `json:"templates"`
}

// String returns a string or text field, including the resolved value of a secret.
func (v Values) String(key string) string {
	entry := v.entry(key)
	if entry.typ != valueStringType && entry.typ != valueTextType {
		v.wrongType(key, entry.typ, valueStringType)
	}
	return entry.value.(string)
}

// Int returns an int field with full int64 precision.
func (v Values) Int(key string) int64 { return v.get(key, valueIntType).(int64) }

// Float returns a finite float field.
func (v Values) Float(key string) float64 { return v.get(key, valueFloatType).(float64) }

// IntRange returns the inclusive bounds of the integer range named by key.
// A missing key or wrong type panics with the full field path.
//
//	read := func(v config.Values) (int64, int64) { return v.IntRange("length") }
//
// See https://alonabot.github.io/docs/reference/config-schema
func (v Values) IntRange(key string) (low, high int64) {
	pair := v.get(key, valueIntRangeType).([2]int64)
	return pair[0], pair[1]
}

// FloatRange returns the inclusive bounds of the floating-point range named by key.
// A missing key or wrong type panics with the full field path.
//
//	read := func(v config.Values) (float64, float64) { return v.FloatRange("ratio") }
//
// See https://alonabot.github.io/docs/reference/config-schema
func (v Values) FloatRange(key string) (low, high float64) {
	pair := v.get(key, valueFloatRangeType).([2]float64)
	return pair[0], pair[1]
}

// Date returns the date named by key at midnight UTC, or the zero time when empty.
// A missing key or wrong type panics with the full field path.
//
//	read := func(v config.Values) time.Time { return v.Date("start") }
//
// See https://alonabot.github.io/docs/reference/config-schema
func (v Values) Date(key string) time.Time { return v.get(key, valueDateType).(time.Time) }

// DateTime returns the instant named by key with its RFC 3339 offset, or the zero time when empty.
// A missing key or wrong type panics with the full field path.
//
//	read := func(v config.Values) time.Time { return v.DateTime("deadline") }
//
// See https://alonabot.github.io/docs/reference/config-schema
func (v Values) DateTime(key string) time.Time { return v.get(key, valueDateTimeType).(time.Time) }

// TimeOfDay returns the duration since midnight for key, or zero when empty.
// A missing key or wrong type panics with the full field path.
//
//	read := func(v config.Values) time.Duration { return v.TimeOfDay("remind_at") }
//
// See https://alonabot.github.io/docs/reference/config-schema
func (v Values) TimeOfDay(key string) time.Duration {
	clock := v.get(key, valueTimeType).(time.Time)
	return time.Duration(clock.Hour())*time.Hour + time.Duration(clock.Minute())*time.Minute
}

// Bool returns a bool field.
func (v Values) Bool(key string) bool { return v.get(key, valueBoolType).(bool) }

// Strings returns a copy of a list declared without items.
func (v Values) Strings(key string) []string {
	return slices.Clone(v.get(key, valueStringsType).([]string))
}

// Object returns the view of an object field's items.
func (v Values) Object(key string) Values { return v.get(key, valueObjectType).(Values) }

// Objects returns a copy of the list of read-only object views.
func (v Values) Objects(key string) []Values {
	return slices.Clone(v.get(key, valueObjectsType).([]Values))
}

// Dict returns a copy of a dict, including independent copies of each raw JSON value.
func (v Values) Dict(key string) map[string]json.RawMessage {
	source := v.get(key, valueDictType).(map[string]json.RawMessage)
	result := make(map[string]json.RawMessage, len(source))
	for name, raw := range source {
		result[name] = bytes.Clone(raw)
	}
	return result
}

// Template returns a template field. If none is selected, its Key is empty.
func (v Values) Template(key string) Template { return v.get(key, valueTemplateType).(Template) }

// TemplateList returns a copy of the list of selected templates.
func (v Values) TemplateList(key string) []Template {
	return slices.Clone(v.get(key, valueTemplateListType).([]Template))
}

// Key returns the selected template key, or an empty string if none was selected.
func (t Template) Key() string { return t.templateKey }

// WithOverrides returns a new view with the supplied overrides applied to its root configuration.
//
//	view, err := values.WithOverrides(map[string]json.RawMessage{"limit": json.RawMessage(`20`)})
//
// Use full dotted paths to fields declared with profile: true, even on a nested
// view. The call requires prepared Values and returns to the same view path. Override values
// are validated without running the loader or filling new defaults. Invalid
// paths or values return an error.
func (v Values) WithOverrides(overrides map[string]json.RawMessage) (Values, error) {
	if resolved, ok := dbhook.ResolveConfig(&v); ok {
		return resolved.WithOverrides(overrides)
	}

	// 1. Apply overrides to the root so a nested view uses the same field paths.
	raw, err := v.source.schema.ApplyProfile(v.source.raw, overrides)
	if err != nil {
		return Values{}, err
	}
	source := &valueSource{schema: v.source.schema, raw: raw}

	// 2. Find and decode the same view in the updated document.
	if v.path != "" {
		selected, err := prepareJSON(raw)
		if err != nil {
			return Values{}, err
		}
		for _, key := range strings.Split(v.path, ".") {
			switch object := selected.(type) {
			case map[string]any:
				selected = object[key]
			case []any:
				i, err := strconv.Atoi(key)
				if err != nil || i < 0 || i >= len(object) {
					return Values{}, fmt.Errorf("config path %q is absent after profile overrides", v.path)
				}
				selected = object[i]
			default:
				return Values{}, fmt.Errorf("config path %q is absent after profile overrides", v.path)
			}
		}
		if selected == nil {
			return Values{}, fmt.Errorf("config path %q is absent after profile overrides", v.path)
		}

		raw, err = json.Marshal(selected)
		if err != nil {
			return Values{}, err
		}
	}

	values, err := decodeValues(v.declarations, raw, v.path, source)
	values.templateKey = v.templateKey
	return values, err
}

// entry reads the declared field and panics with its full path if it is missing.
func (v Values) entry(key string) valueEntry {
	if resolved, ok := dbhook.ResolveConfig(&v); ok {
		return resolved.entry(key)
	}
	entry, ok := v.fields[key]
	if !ok {
		panic(fmt.Sprintf("config key %q is not declared", valuePath(v.path, key)))
	}
	return entry
}

// get returns a declared value and panics if the field has a different type.
func (v Values) get(key, typ string) any {
	entry := v.entry(key)
	if entry.typ != typ {
		v.wrongType(key, entry.typ, typ)
	}
	return entry.value
}

// wrongType panics with the full path, actual type and expected type.
func (v Values) wrongType(key, actual, want string) {
	if resolved, ok := dbhook.ResolveConfig(&v); ok {
		resolved.wrongType(key, actual, want)
		return
	}
	panic(fmt.Sprintf("config key %q is %s, not %s", valuePath(v.path, key), actual, want))
}

// valuePath appends key to a dotted path, omitting the separator at the root.
func valuePath(parent, key string) string {
	if parent == "" {
		return key
	}
	return parent + "." + key
}

// newValues builds an independent read-only view from a prepared schema and full JSON document.
func newValues(schema, raw []byte) (Values, error) {
	var declarations map[string]json.RawMessage
	if len(schema) != 0 {
		if err := json.Unmarshal(schema, &declarations); err != nil {
			return Values{}, fmt.Errorf("decode config declarations: %w", err)
		}
	}
	fields := make(map[string]valueDeclaration, len(declarations))
	for name, raw := range declarations {
		var field valueDeclaration
		if err := json.Unmarshal(raw, &field); err != nil {
			return Values{}, fmt.Errorf("decode config declaration %q: %w", name, err)
		}
		fields[name] = field
	}
	description, problems := configschema.Parse(schema)
	if len(problems) != 0 {
		return Values{}, fmt.Errorf("invalid config schema at %s: %s", problems[0].Path, problems[0].Message)
	}
	return decodeValues(fields, raw, "", &valueSource{schema: description, raw: bytes.Clone(raw)})
}

// decodeValues decodes the declared fields of a JSON object and returns a field path on failure.
func decodeValues(declarations map[string]valueDeclaration, raw []byte, path string, source *valueSource) (Values, error) {
	var object map[string]json.RawMessage
	if err := json.Unmarshal(raw, &object); err != nil {
		return Values{}, fmt.Errorf("decode config object at %q: %w", path, err)
	}
	values := Values{fields: make(map[string]valueEntry, len(declarations)), path: path, source: source, declarations: declarations}
	for key, declaration := range declarations {
		entry, err := decodeValue(declaration, object[key], valuePath(path, key), source)
		if err != nil {
			return Values{}, fmt.Errorf("decode config key %q: %w", valuePath(path, key), err)
		}
		values.fields[key] = entry
	}
	return values, nil
}

// decodeValue decodes a validated field into its matching accessor type and keeps the source for nested views.
func decodeValue(declaration valueDeclaration, raw json.RawMessage, path string, source *valueSource) (valueEntry, error) {
	entry := valueEntry{typ: declaration.Type}
	var err error
	switch declaration.Type {
	case valueDateType, valueTimeType, valueDateTimeType:
		var text string
		if err := json.Unmarshal(raw, &text); err != nil {
			return valueEntry{}, err
		}
		entry.value = time.Time{}
		if text != "" {
			layout := time.DateOnly
			switch declaration.Type {
			case valueTimeType:
				layout = "15:04"
			case valueDateTimeType:
				layout = time.RFC3339
			}
			entry.value, err = time.Parse(layout, text)
		}
	case valueIntType:
		number, parseErr := prepareJSON(raw)
		if parseErr != nil {
			return valueEntry{}, parseErr
		}
		if declaration.Slider.Range {
			pair := number.([]any)
			entry.typ, entry.value = valueIntRangeType, [2]int64{preparedInt(pair[0]), preparedInt(pair[1])}
		} else {
			entry.value = preparedInt(number)
		}
	case valueFloatType:
		if declaration.Slider.Range {
			var pair [2]float64
			err = json.Unmarshal(raw, &pair)
			entry.typ, entry.value = valueFloatRangeType, pair
			break
		}
		var value float64
		err = json.Unmarshal(raw, &value)
		entry.value = value
	case valueObjectType:
		entry.value, err = decodeValues(declaration.Items, raw, path, source)
	case valueListType:
		if declaration.Items == nil {
			var values []string
			err = json.Unmarshal(raw, &values)
			entry.typ, entry.value = valueStringsType, values
		} else {
			var objects []json.RawMessage
			if err = json.Unmarshal(raw, &objects); err != nil {
				return valueEntry{}, err
			}
			values := make([]Values, len(objects))
			for i, object := range objects {
				values[i], err = decodeValues(declaration.Items, object, valuePath(path, strconv.Itoa(i)), source)
				if err != nil {
					return valueEntry{}, err
				}
			}
			entry.typ, entry.value = valueObjectsType, values
		}
	case valueDictType:
		var values map[string]json.RawMessage
		err = json.Unmarshal(raw, &values)
		entry.value = values
	case valueTemplateType:
		entry.value, err = decodeTemplate(declaration, raw, path, source)
	case valueTemplateListType:
		var objects []json.RawMessage
		if err = json.Unmarshal(raw, &objects); err != nil {
			return valueEntry{}, err
		}
		values := make([]Template, len(objects))
		for i, object := range objects {
			values[i], err = decodeTemplate(declaration, object, valuePath(path, strconv.Itoa(i)), source)
			if err != nil {
				return valueEntry{}, err
			}
		}
		entry.value = values
	default:
		entry.value, err = prepareJSON(raw)
	}
	return entry, err
}

// preparedInt preserves exact integers in decimal or exponent notation after schema validation.
func preparedInt(value any) int64 {
	integer, _ := new(big.Rat).SetString(string(value.(json.Number)))
	return integer.Num().Int64()
}

// decodeTemplate decodes a selected template and preserves just the path and source when no template is selected.
func decodeTemplate(declaration valueDeclaration, raw json.RawMessage, path string, source *valueSource) (Template, error) {
	if len(raw) == 0 {
		return Template{Values: Values{path: path, source: source}}, nil
	}
	var selection map[string]json.RawMessage
	if err := json.Unmarshal(raw, &selection); err != nil {
		return Template{}, err
	}
	for key, raw := range selection {
		values, err := decodeValues(declaration.Templates[key].Items, raw, valuePath(path, key), source)
		if err != nil {
			return Template{}, err
		}
		values.templateKey = key
		return Template{Values: values}, nil
	}
	return Template{Values: Values{path: path, source: source}}, nil
}
