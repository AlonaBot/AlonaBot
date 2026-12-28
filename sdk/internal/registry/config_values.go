package registry

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/AlonaBot/AlonaBot/contracts/configschema"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
)

// Config holds one object at a fixed revision or a function that reads
// the current subplugin configuration. Call Snapshot before reading
// several fields. Any child you get from that result uses the same revision.
//
// Concurrent reads are safe. Do not edit the maps, slices or JSON bytes
// stored here. Accessors panic on an invalid path or the wrong type.
// The public binder uses [Config.BindField] to return an error instead.
type Config struct {
	// resolve reads the latest base settings for a subplugin.
	// It is nil when this view already holds its fields.
	resolve func() Config

	fields map[string]valueEntry

	// path locates this object in the complete document.
	// It can include list indices and selected template keys.
	path valuePath

	// templateKey is empty for ordinary objects and unselected templates.
	templateKey  string
	templateJSON json.RawMessage

	// source holds the original document for this revision.
	// A child uses it if the caller applies Profile overrides.
	source *valueSource

	// declarations lists the schema fields needed to rebuild this object
	// after applying Profile overrides.
	declarations []*configschema.Field
}

// valueSource holds the whole configuration for one revision.
// raw keeps undeclared keys. It must not share bytes with the caller's input.
type valueSource struct {
	schema *configschema.Schema
	raw    json.RawMessage
}

// ConfigTemplate holds the selected template key and a read-only view of its fields. Key is empty when no template is selected.
// Reading fields from an unselected template panics.
type ConfigTemplate struct{ Config }

// valueEntry stores the schema type and its Go value.
// For example, int and int ranges share a schema type. They store different
// Go values so Int cannot be used on a range.
type valueEntry struct {
	fieldType configschema.FieldType
	value     any
}

// String returns a string or text field, including the resolved value of a secret.
func (v Config) String(key string) string {
	v = v.Snapshot()
	entry := v.entry(key)
	if entry.fieldType != configschema.TypeString && entry.fieldType != configschema.TypeText {
		v.wrongType(key, entry, valueEntry{fieldType: configschema.TypeString})
	}
	return entry.value.(string)
}

// Int returns an int field with full int64 precision.
func (v Config) Int(key string) int64 { return read[int64](v, key, configschema.TypeInt) }

// Float returns a finite float field.
func (v Config) Float(key string) float64 { return read[float64](v, key, configschema.TypeFloat) }

// IntRange returns the inclusive bounds of the integer range named by key.
// A missing key or wrong type panics with the full field path.
func (v Config) IntRange(key string) (low, high int64) {
	pair := read[[2]int64](v, key, configschema.TypeInt)
	return pair[0], pair[1]
}

// FloatRange returns the inclusive bounds of the floating-point range named by key.
// A missing key or wrong type panics with the full field path.
func (v Config) FloatRange(key string) (low, high float64) {
	pair := read[[2]float64](v, key, configschema.TypeFloat)
	return pair[0], pair[1]
}

// Date returns the date named by key at midnight UTC, or the zero time when empty.
// A missing key or wrong type panics with the full field path.
func (v Config) Date(key string) time.Time { return read[time.Time](v, key, configschema.TypeDate) }

// DateTime returns the instant named by key with its RFC 3339 offset, or the zero time when empty.
// A missing key or wrong type panics with the full field path.
func (v Config) DateTime(key string) time.Time {
	return read[time.Time](v, key, configschema.TypeDateTime)
}

// TimeOfDay returns the duration since midnight for key, or zero when empty.
// A missing key or wrong type panics with the full field path.
func (v Config) TimeOfDay(key string) time.Duration {
	return read[time.Duration](v, key, configschema.TypeTime)
}

// Bool returns a bool field.
func (v Config) Bool(key string) bool { return read[bool](v, key, configschema.TypeBool) }

// Strings returns a copy of a list declared without items.
func (v Config) Strings(key string) []string {
	return slices.Clone(read[[]string](v, key, configschema.TypeList))
}

// Object returns the view of an object field's items.
func (v Config) Object(key string) Config { return read[Config](v, key, configschema.TypeObject) }

// Objects returns the immutable object views for conversion to a public slice.
func (v Config) Objects(key string) []Config {
	return read[[]Config](v, key, configschema.TypeList)
}

// Dict returns a copy of a dict, including independent copies of each raw JSON value.
func (v Config) Dict(key string) map[string]json.RawMessage {
	source := read[map[string]json.RawMessage](v, key, configschema.TypeDict)
	result := make(map[string]json.RawMessage, len(source))
	for name, raw := range source {
		result[name] = bytes.Clone(raw)
	}
	return result
}

// DecodeDictEntry reads one JSON value into dst. Pass a non-nil pointer
// to a new destination. If the call fails, discard the destination.
// Decoding may have changed it before the mismatch was found.
//
// A RawMessage gets its own copy of the JSON bytes. For another type,
// encoding the decoded value again must preserve the whole value.
// Errors omit the decoder's message because it may quote secret data.
func DecodeDictEntry(raw json.RawMessage, dst any) error {
	// 1. Copy raw bytes for RawMessage. For a typed destination, decode
	// directly into its type to avoid rounding large integers.
	if message, ok := dst.(*json.RawMessage); ok {
		*message = bytes.Clone(raw)
		return nil
	}

	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(dst); err != nil {
		return errors.New("incompatible JSON value")
	}

	// 2. Reject a destination that cannot preserve the original value.
	// Compare it after re-encoding: formatting may differ, but a rounded
	// number or a missing object field is an error.
	encoded, err := json.Marshal(dst)
	if err != nil {
		return errors.New("cannot encode decoded value")
	}
	if !bytes.Equal(raw, encoded) {
		// Compare the values when the bytes differ.
		// Spaces, object key order and a spelling like 1.0 may change.
		before, _ := prepareJSON(raw) // Both inputs are already valid JSON.
		after, _ := prepareJSON(encoded)
		if !configschema.EqualValues(before, after) {
			return errors.New("conversion loses information")
		}
	}
	return nil
}

// Template returns a template field. If none is selected, its Key is empty.
func (v Config) Template(key string) ConfigTemplate {
	return read[ConfigTemplate](v, key, configschema.TypeTemplate)
}

// TemplateList returns immutable templates for conversion to a public slice.
func (v Config) TemplateList(key string) []ConfigTemplate {
	return read[[]ConfigTemplate](v, key, configschema.TypeTemplateList)
}

// Key returns the selected template key, or an empty string if none was selected.
func (t ConfigTemplate) Key() string { return t.templateKey }

// WithOverrides applies the supplied keys to a copy of the whole document.
// Keys start at the root even if v is a nested object. Return the same
// object, list item or template from the new document.
// If an override is invalid or the child is missing, return an error and
// keep the old configuration. A nil map requests no changes.
func (v Config) WithOverrides(overrides map[string]json.RawMessage) (Config, error) {
	// 1. Take one snapshot and apply overrides to a copy of its root.
	// Keys such as "database.port" keep their meaning from any child view.
	v = v.Snapshot()
	raw, err := v.source.schema.ApplyProfile(v.source.raw, overrides)
	if err != nil {
		return Config{}, err
	}
	source := &valueSource{schema: v.source.schema, raw: raw}

	// 2. Restore the caller's position in the new document.
	// Follow the saved path, including list indices and template keys.
	// Return an error if the child no longer exists; do not read the root.
	if len(v.path) != 0 {
		selected, err := prepareJSON(raw)
		if err != nil {
			return Config{}, err
		}
		for _, key := range v.path {
			switch object := selected.(type) {
			case map[string]any:
				selected = object[key]
			case []any:
				i, err := strconv.Atoi(key)
				if err != nil || i < 0 || i >= len(object) {
					return Config{}, fmt.Errorf("config path %q is absent after profile overrides", v.path)
				}
				selected = object[i]
			default:
				return Config{}, fmt.Errorf("config path %q is absent after profile overrides", v.path)
			}
		}
		if selected == nil {
			return Config{}, fmt.Errorf("config path %q is absent after profile overrides", v.path)
		}

		raw, err = json.Marshal(selected)
		if err != nil {
			return Config{}, err
		}
	}

	// 3. Return the same view backed by the new root.
	// Keep the template key separately because the child's JSON has only
	// the selected template's fields.
	values, err := decodeValues(v.declarations, raw, v.path, source)
	values.templateKey = v.templateKey
	if v.templateKey != "" {
		values.templateJSON = raw
	}
	return values, err
}

// Snapshot reads the current settings when v is a saved subplugin view.
// If v already holds its fields, return it as is.
// Reuse this result when reading multiple fields. Otherwise one read
// might see settings A and another might see settings B.
func (v Config) Snapshot() Config {
	if v.resolve != nil {
		return v.resolve()
	}
	return v
}

// BindField finds key inside the current object.
// Return the full path even if key is missing, so the binder can point
// to the field without printing its value.
// On success the value still belongs to the snapshot. Copy any mutable
// data before returning the result to a caller.
func (v Config) BindField(key string) (string, any, error) {
	entry, err := v.lookup(key)
	return v.path.child(key).String(), entry.value, err
}

// lookup follows a path through schema objects starting at v.
// Fail if an item is empty or unknown, or if a dot comes after a non-object.
// For example, "mirrors.0.url" cannot index a list here.
func (v Config) lookup(key string) (valueEntry, error) {
	for {
		name, rest, more := strings.Cut(key, ".")
		if name == "" {
			return valueEntry{}, errors.New("empty path segment")
		}
		entry, ok := v.fields[name]
		if !ok {
			return valueEntry{}, errors.New("undeclared field")
		}
		if !more {
			return entry, nil
		}

		// Continue only through an object.
		// A caller must select a template before reading its fields.
		child, ok := entry.value.(Config)
		if !ok {
			return valueEntry{}, fmt.Errorf("%s is %s, not object", v.path.child(name), entry.label())
		}
		v, key = child, rest
	}
}

// entry converts lookup errors into the accessor panic with the full path.
// BindField bypasses entry so the binder can report errors without recovery.
func (v Config) entry(key string) valueEntry {
	entry, err := v.lookup(key)
	if err != nil {
		panic(fmt.Sprintf("config key %q is not declared", v.path.child(key)))
	}
	return entry
}

// read gets one snapshot and checks both the schema type and the Go value.
// Date and DateTime both use time.Time, but have different schema types.
// Int and IntRange share a schema type, but return different Go values.
func read[T any](v Config, key string, typ configschema.FieldType) T {
	v = v.Snapshot()
	entry := v.entry(key)
	value, ok := entry.value.(T)
	if entry.fieldType != typ || !ok {
		v.wrongType(key, entry, valueEntry{fieldType: typ, value: value})
	}
	return value
}

// label preserves the accessor names shown in type mismatch diagnostics.
func (e valueEntry) label() string {
	switch e.value.(type) {
	case [2]int64, [2]float64:
		return string(e.fieldType) + " range"
	case []string:
		return string(e.fieldType) + " of strings"
	case []Config:
		return string(e.fieldType) + " of objects"
	}
	return string(e.fieldType)
}

// wrongType panics with the full path, actual type and expected type.
func (v Config) wrongType(key string, actual, want valueEntry) {
	panic(fmt.Sprintf("config key %q is %s, not %s", v.path.child(key), actual.label(), want.label()))
}

// valuePath tracks declared fields, list indices and selected template keys.
type valuePath []string

// child extends a path without sharing writable capacity with its siblings.
func (path valuePath) child(key string) valuePath { return append(slices.Clip(path), key) }

// String formats a path for diagnostics only.
func (path valuePath) String() string { return strings.Join(path, ".") }

// decodeValues decodes the declared fields of a JSON object and returns a field path on failure.
func decodeValues(declarations []*configschema.Field, raw []byte, path valuePath, source *valueSource) (Config, error) {
	var object map[string]json.RawMessage
	if err := json.Unmarshal(raw, &object); err != nil {
		return Config{}, fmt.Errorf("decode config object at %q: %w", path, err)
	}

	// The raw object can contain other keys. Only the schema decides
	// which keys become readable fields.
	values := Config{fields: make(map[string]valueEntry, len(declarations)), path: path, source: source, declarations: declarations}
	for _, declaration := range declarations {
		key := declaration.Name()
		entry, err := decodeValue(declaration, object[key], path.child(key), source)
		if err != nil {
			return Config{}, fmt.Errorf("decode config key %q: %w", path.child(key), err)
		}
		values.fields[key] = entry
	}
	return values, nil
}

// decodeValue reads one field for use by accessors and Bind.
// This runs after the schema checked integer limits and range lengths.
// A template without a selection has no fields.
// Give child views the same root document so overrides use this revision.
func decodeValue(declaration *configschema.Field, raw json.RawMessage, path valuePath, source *valueSource) (valueEntry, error) {
	entry := valueEntry{fieldType: declaration.Type()}
	var err error
	switch declaration.Type() {
	case configschema.TypeDate, configschema.TypeTime, configschema.TypeDateTime:
		var text string
		if err := json.Unmarshal(raw, &text); err != nil {
			return valueEntry{}, err
		}
		entry.value = time.Time{}
		if text != "" {
			layout := time.DateOnly
			switch declaration.Type() {
			case configschema.TypeTime:
				layout = "15:04"
			case configschema.TypeDateTime:
				layout = time.RFC3339
			}
			entry.value, err = time.Parse(layout, text)
		}

		// Store elapsed time since midnight, not the date used by the parser.
		// Midnight and an empty field both return zero.
		if declaration.Type() == configschema.TypeTime {
			clock := entry.value.(time.Time)
			entry.value = time.Duration(clock.Hour())*time.Hour + time.Duration(clock.Minute())*time.Minute
		}
	case configschema.TypeInt:
		// Keep the number as text until preparedInt reads it.
		// This avoids rounding large values written in exponent form.
		number, parseErr := prepareJSON(raw)
		if parseErr != nil {
			return valueEntry{}, parseErr
		}
		if declaration.RangeSlider() {
			pair := number.([]any)
			entry.value = [2]int64{preparedInt(pair[0]), preparedInt(pair[1])}
		} else {
			entry.value = preparedInt(number)
		}
	case configschema.TypeFloat:
		if declaration.RangeSlider() {
			var pair [2]float64
			err = json.Unmarshal(raw, &pair)
			entry.value = pair
			break
		}
		var value float64
		err = json.Unmarshal(raw, &value)
		entry.value = value
	case configschema.TypeObject:
		entry.value, err = decodeValues(declaration.Items(), raw, path, source)
	case configschema.TypeList:
		// Use the schema to distinguish strings from objects.
		// An empty list does not tell us which kind it is.
		items := declaration.Items()
		if items == nil {
			var values []string
			err = json.Unmarshal(raw, &values)
			entry.value = values
		} else {
			var objects []json.RawMessage
			if err = json.Unmarshal(raw, &objects); err != nil {
				return valueEntry{}, err
			}
			values := make([]Config, len(objects))
			for i, object := range objects {
				values[i], err = decodeValues(items, object, path.child(strconv.Itoa(i)), source)
				if err != nil {
					return valueEntry{}, err
				}
			}
			entry.value = values
		}
	case configschema.TypeDict:
		// Keep the JSON for each entry until Bind knows the target map type.
		var values map[string]json.RawMessage
		err = json.Unmarshal(raw, &values)
		entry.value = values
	case configschema.TypeTemplate:
		entry.value, err = decodeTemplate(declaration.TemplateItems, raw, path, source)
	case configschema.TypeTemplateList:
		var objects []json.RawMessage
		if err = json.Unmarshal(raw, &objects); err != nil {
			return valueEntry{}, err
		}

		// Fetch schema fields once per key. A list can use different templates.
		itemsByKey := make(map[string][]*configschema.Field)
		templateItems := func(key string) []*configschema.Field {
			items, ok := itemsByKey[key]
			if !ok {
				items = declaration.TemplateItems(key)
				itemsByKey[key] = items
			}
			return items
		}

		// Include the list index so errors and overrides locate the right item.
		values := make([]ConfigTemplate, len(objects))
		for i, object := range objects {
			values[i], err = decodeTemplate(templateItems, object, path.child(strconv.Itoa(i)), source)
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
func decodeTemplate(templateItems func(string) []*configschema.Field, raw json.RawMessage, path valuePath, source *valueSource) (ConfigTemplate, error) {
	if len(raw) == 0 {
		return ConfigTemplate{Config: Config{path: path, source: source}}, nil
	}

	var selection map[string]json.RawMessage
	if err := json.Unmarshal(raw, &selection); err != nil {
		return ConfigTemplate{}, err
	}

	// The schema allows one selection. Unwrap that key to read its fields.
	for key, raw := range selection {
		values, err := decodeValues(templateItems(key), raw, path.child(key), source)
		if err != nil {
			return ConfigTemplate{}, err
		}
		values.templateKey = key
		values.templateJSON = raw
		return ConfigTemplate{Config: values}, nil
	}
	return ConfigTemplate{Config: Config{path: path, source: source}}, nil
}

// BindConfig creates a view that a subplugin can save during registration.
// It does not read the configuration yet. Once the settings are ready,
// resolve must return the current object and allow concurrent calls.
// Do not return another view that defers the read.
func BindConfig(resolve func() Config) Config { return Config{resolve: resolve} }

// ConfigFieldPath returns a path relative to the current object or "-" to skip.
// A config tag uses its exact text. An empty config tag is an error at
// lookup time. A json tag like ",omitempty" does not name the field.
// In that case use the Go field name and ignore the option.
func ConfigFieldPath(field reflect.StructField) string {
	if path, ok := field.Tag.Lookup("config"); ok {
		return path
	}
	if name, _, _ := strings.Cut(field.Tag.Get("json"), ","); name != "" {
		return name
	}

	// Keep acronyms together so URLValue becomes url_value.
	chars := []rune(field.Name)
	var name strings.Builder
	for i, ch := range chars {
		if i > 0 && unicode.IsUpper(ch) && chars[i-1] != '_' {
			if !unicode.IsUpper(chars[i-1]) || i+1 < len(chars) && unicode.IsLower(chars[i+1]) {
				name.WriteByte('_')
			}
		}
		name.WriteRune(unicode.ToLower(ch))
	}
	return name.String()
}

// WithString returns an independent template with one declared string changed.
func (v ConfigTemplate) WithString(key, value string) (ConfigTemplate, error) {
	entry, ok := v.fields[key]
	if !ok || (entry.fieldType != configschema.TypeString && entry.fieldType != configschema.TypeText) {
		return ConfigTemplate{}, fmt.Errorf("config: %s: expected a string field", v.path.child(key))
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(v.templateJSON, &fields); err != nil {
		return ConfigTemplate{}, err
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return ConfigTemplate{}, err
	}
	fields[key] = encoded
	raw, err := json.Marshal(fields)
	if err != nil {
		return ConfigTemplate{}, err
	}
	next, err := decodeValues(v.declarations, raw, v.path, v.source)
	if err != nil {
		return ConfigTemplate{}, err
	}
	next.templateKey, next.templateJSON = v.templateKey, raw
	return ConfigTemplate{next}, nil
}

// TemplateValue rejects rows bound to a different plugin, Profile or revision.
func (v Config) TemplateValue(row ConfigTemplate) (any, error) {
	if row.source != v.source {
		return nil, errcode.FailedPrecondition.New("template is not from the current base configuration")
	}
	if row.templateKey == "" {
		return map[string]any{}, nil
	}
	return map[string]json.RawMessage{row.templateKey: row.templateJSON}, nil
}
