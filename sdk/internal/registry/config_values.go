package registry

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/AlonaBot/AlonaBot/contracts/configschema"
)

// Config represents a resolved, immutable object or a lazy subplugin view.
// Resolve a lazy view once per read operation before inspecting its fields.
// Nested views stay attached to the selected revision. Concurrent readers
// may share it, but must not write to its borrowed maps, slices or raw JSON.
//
// Accessors panic on undeclared paths and type mismatches. The public
// struct binder uses [Config.BindField] to report lookup errors instead.
type Config struct {
	// resolve is non-nil only on a lazy view and reads the current base revision.
	resolve func() Config

	fields map[string]valueEntry

	// path includes list indices and selections to recover this child from the root.
	path valuePath

	// templateKey is empty for ordinary objects and unselected templates.
	templateKey string

	// source shares the root across all views from one revision.
	source *valueSource

	// declarations let overrides rebuild this view without changing the source.
	declarations []*configschema.Field
}

// valueSource keeps the root document shared by all views of one revision.
// Its private bytes include undeclared keys and must not alias a caller's buffer.
type valueSource struct {
	schema *configschema.Schema
	raw    json.RawMessage
}

// ConfigTemplate holds the selected template key and a read-only view of its fields. Key is empty when no template is selected.
// Reading fields from an unselected template panics.
type ConfigTemplate struct{ Config }

// valueEntry preserves both schema type and accessor shape. For example,
// an int and an int range have the same fieldType but different Go values.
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

// DecodeDictEntry decodes one prepared JSON value into a non-nil pointer.
// The caller supplies fresh storage and must discard it on error: decoding
// can modify dst before a mismatch is detected. A RawMessage receives its
// own copy. Other targets must preserve the JSON value when re-encoded.
//
// Errors omit decoder text because a custom unmarshaler may quote secrets.
func DecodeDictEntry(raw json.RawMessage, dst any) error {
	if message, ok := dst.(*json.RawMessage); ok {
		*message = bytes.Clone(raw)
		return nil
	}

	// 1. Decode straight into the requested type, including wide integers.
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(dst); err != nil {
		return errors.New("incompatible JSON value")
	}

	// 2. Reject silent changes such as a dropped object field, a rounded
	// integer, a truncated array or null decoding to a scalar's zero value.
	encoded, err := json.Marshal(dst)
	if err != nil {
		return errors.New("cannot encode decoded value")
	}
	if !bytes.Equal(raw, encoded) {
		// Key order, whitespace and equivalent number spellings may change.
		// Compare decoded values without first rounding numbers to float64.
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

// WithOverrides applies root-relative profile paths to a prepared snapshot
// and returns the same object, list element or selected template in the
// result. Invalid overrides or a missing path leave the source untouched.
// A nil map makes no changes. The zero Config has no root to override.
func (v Config) WithOverrides(overrides map[string]json.RawMessage) (Config, error) {
	v = v.Snapshot()

	// 1. Apply overrides to the root so a nested view uses the same field paths.
	raw, err := v.source.schema.ApplyProfile(v.source.raw, overrides)
	if err != nil {
		return Config{}, err
	}
	source := &valueSource{schema: v.source.schema, raw: raw}

	// 2. Follow the saved path through the new document. Internal paths
	// can include indices and template keys, unlike public field lookups.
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

	// 3. Decode only this view. Its selected key belongs to the parent
	// object and is not present in the child document passed to decodeValues.
	values, err := decodeValues(v.declarations, raw, v.path, source)
	values.templateKey = v.templateKey
	return values, err
}

// Snapshot resolves a lazy view against the current plugin base once.
// It returns an already resolved view unchanged, without copying its tree.
// Keep the result throughout a multi-field read; resolving each field
// separately could combine revisions across a hot update.
func (v Config) Snapshot() Config {
	if v.resolve != nil {
		return v.resolve()
	}
	return v
}

// BindField looks up a relative key on a resolved snapshot. It returns
// the full diagnostic path even on failure, so the binder can identify the
// destination field without including the source value in the error.
// On success the value is borrowed: copy mutable storage before exposing it.
func (v Config) BindField(key string) (string, any, error) {
	entry, err := v.lookup(key)
	return v.path.child(key).String(), entry.value, err
}

// lookup follows a relative path through declared objects in a resolved
// view. Empty segments, unknown keys and descent through a non-object fail.
// List indices, template selections and dictionary keys are not path syntax.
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

		// A template embeds Config, but selecting a template is the
		// caller's decision. Only a plain object can continue this path.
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

// read resolves v once, then checks the declared type and Go shape.
// Checking only T would make dates and timestamps interchangeable; checking
// only typ would accept scalar accessors for range fields.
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
	// 1. Read raw children without converting their numbers or guessing their types.
	var object map[string]json.RawMessage
	if err := json.Unmarshal(raw, &object); err != nil {
		return Config{}, fmt.Errorf("decode config object at %q: %w", path, err)
	}

	// 2. Decode declared fields only. Keep the root and path so overrides
	// can reconstruct any child view later without changing this snapshot.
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

// decodeValue converts a validated field to the shape shared by direct
// accessors and the binder. Schema validation establishes range lengths
// and integer bounds. A missing template has no selected fields.
// Pass the same source to every child so its overrides use this revision.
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

		// Store the accessor's duration, not the parser's placeholder
		// date. Empty values and midnight both mean zero elapsed time.
		if declaration.Type() == configschema.TypeTime {
			clock := entry.value.(time.Time)
			entry.value = time.Duration(clock.Hour())*time.Hour + time.Duration(clock.Minute())*time.Minute
		}
	case configschema.TypeInt:
		// Keep decimal and exponent spellings exact until integer conversion.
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
		// The schema decides the list shape even when there are no elements.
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
		// Defer entry conversion until the caller supplies a destination type.
		var values map[string]json.RawMessage
		err = json.Unmarshal(raw, &values)
		entry.value = values
	case configschema.TypeTemplate:
		entry.value, err = decodeTemplate(declaration.TemplateItems, raw, path, source)
	case configschema.TypeTemplateList:
		// 1. Read raw selections and prepare to reuse field declarations by key.
		var objects []json.RawMessage
		if err = json.Unmarshal(raw, &objects); err != nil {
			return valueEntry{}, err
		}
		itemsByKey := make(map[string][]*configschema.Field)
		templateItems := func(key string) []*configschema.Field {
			items, ok := itemsByKey[key]
			if !ok {
				items = declaration.TemplateItems(key)
				itemsByKey[key] = items
			}
			return items
		}

		// 2. Rebuild each view in order, retaining its index for errors and overrides.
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

	// 1. Read the selection object. The schema permits at most one key.
	var selection map[string]json.RawMessage
	if err := json.Unmarshal(raw, &selection); err != nil {
		return ConfigTemplate{}, err
	}

	// 2. Decode the selected fields and retain their selection key. An
	// empty object still yields a view rooted in this revision.
	for key, raw := range selection {
		values, err := decodeValues(templateItems(key), raw, path.child(key), source)
		if err != nil {
			return ConfigTemplate{}, err
		}
		values.templateKey = key
		return ConfigTemplate{Config: values}, nil
	}
	return ConfigTemplate{Config: Config{path: path, source: source}}, nil
}

// BindConfig returns a lazy subplugin view without reading it at registration.
// resolve must be safe for concurrent reads after preparation and return a
// resolved object, not another lazy view. Each new read sees the current base.
func BindConfig(resolve func() Config) Config { return Config{resolve: resolve} }
