package config

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"time"
	"unicode"

	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
)

const (
	// configTag names the struct tag for an explicit path relative to the view.
	configTag = "config"
	// skipField preserves the destination field when used in a config or json tag.
	skipField = "-"
)

// Bind fills a struct with values from this view of the configuration.
//
//	var settings struct {
//		Host string `config:"database.host"`
//		Port uint16 `config:"database.port"`
//	}
//	if err := c.Config().Bind(&settings); err != nil {
//		return err
//	}
//
// Pass a non-nil pointer to a struct as dst. You only need to declare
// the fields you want to read.
//
// A config tag sets the path, as in the example above. If there is no
// config tag, Bind uses the name in the json tag. Without either name,
// Bind converts the Go field name to snake_case, such as BaseURL to base_url.
// A "-" tag value leaves that field alone. Two fields may read the same path.
// Paths start at the current object, not always at the root. See [Config].
//
// Strings and booleans accept named Go types. Integers must fit the
// destination type. For example, a negative value cannot go into uint16.
// A float32 is accepted only if no precision is lost.
//
// Use a two-element array for the lower and upper range bounds.
// Use time.Time for a date or timestamp. Use time.Duration for a time of day.
//
// Use a struct or [Config] for an object. Use [Template] for a template.
// Use a slice for a list. Its element type must match the kind of list.
//
// A dictionary needs a map with string keys. If decoding and re-encoding
// an entry would lose information, Bind returns an error. Use
// map[string]json.RawMessage to keep the original JSON for each entry.
//
// If a field is missing or has the wrong type, Bind returns an error
// with its path and expected Go type. It leaves dst as it was before the call.
// It keeps skipped and unexported fields, including in list elements at
// the same index. Editing a bound map or slice does not change the configuration.
//
// If a saved subplugin view reads configuration A, every field in the
// result comes from A. This also applies to child views stored in dst.
// A later update to B does not change that result. Bind the new view
// (or call Bind again on the saved subplugin view) to read B.
//
// The SDK does not keep dst. If another goroutine reads or writes dst,
// synchronize its access with this call.
//
// See [Read values].
//
// [Read values]: https://alonabot.github.io/en/docs/tutorial/config#read-values
func (v Config) Bind(dst any) error {
	target := reflect.ValueOf(dst)
	if target.Kind() != reflect.Pointer || target.IsNil() || target.Elem().Kind() != reflect.Struct {
		return fmt.Errorf("config: expected a non-nil pointer to a struct, got %T", dst)
	}

	// 1. Copy dst before changing it.
	// Start with its existing values so we can leave skipped fields alone.
	next := reflect.New(target.Elem().Type()).Elem()
	next.Set(target.Elem())

	// 2. Read the configuration once and fill the copy.
	// If the read sees A, every field comes from A even after an update to B.
	if err := bindStruct(next, registry.Config(v).Snapshot()); err != nil {
		return err
	}

	// 3. Replace dst only after all fields have been filled successfully.
	target.Elem().Set(next)
	return nil
}

// bindStruct fills a copy of the destination from the configuration
// that the caller already chose. Two fields can read the same value.
// If a later field fails, the caller discards the whole copy.
func bindStruct(dst reflect.Value, view registry.Config) error {
	for i := range dst.NumField() {
		field := dst.Type().Field(i)
		if !field.IsExported() {
			continue
		}
		key := fieldPath(field)
		if key == skipField {
			continue
		}

		path, value, err := view.BindField(key)
		if err != nil {
			return fmt.Errorf("config: %s: cannot bind %s: %w", path, field.Type, err)
		}
		if err := bindValue(dst.Field(i), value, path); err != nil {
			return err
		}
	}
	return nil
}

// fieldPath returns a path relative to the current object or "-" to skip.
// A config tag uses its exact text. An empty config tag is an error at
// lookup time. A json tag like ",omitempty" does not name the field.
// In that case use the Go field name and ignore the option.
func fieldPath(field reflect.StructField) string {
	// 1. Check the tags before using the Go field name.
	// Pass through an empty config tag so lookup can report it as invalid.
	if path, ok := field.Tag.Lookup(configTag); ok {
		return path
	}
	if name, _, _ := strings.Cut(field.Tag.Get("json"), ","); name != "" {
		return name
	}

	// 2. Convert the Go name to snake_case.
	// Keep acronyms together. For example, URLValue becomes url_value.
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

// bindValue writes one field into the copy of dst.
// Include list positions in path so an error can name a field like mirrors.2.url.
// Report the types, not the original value, which may contain a secret.
func bindValue(dst reflect.Value, value any, path string) error {
	switch v := value.(type) {
	case string:
		if dst.Kind() == reflect.String {
			dst.SetString(v)
			return nil
		}
	case bool:
		if dst.Kind() == reflect.Bool {
			dst.SetBool(v)
			return nil
		}
	case int64:
		return bindInteger(dst, v, path)
	case float64:
		if dst.Kind() == reflect.Float64 || dst.Kind() == reflect.Float32 {
			if dst.Kind() == reflect.Float32 && float64(float32(v)) != v {
				return fmt.Errorf("config: %s: float cannot be represented exactly by %s", path, dst.Type())
			}
			dst.SetFloat(v)
			return nil
		}
	case [2]int64, [2]float64:
		// Check both ends of the range just as we check a single number.
		src := reflect.ValueOf(v)
		if dst.Kind() == reflect.Array && dst.Len() == src.Len() {
			for i := range src.Len() {
				if err := bindValue(dst.Index(i), src.Index(i).Interface(), fmt.Sprintf("%s.%d", path, i)); err != nil {
					return err
				}
			}
			return nil
		}
	case time.Time, time.Duration:
		// A time-of-day field takes time.Duration, not a plain int64.
		if dst.Type() == reflect.TypeOf(v) {
			dst.Set(reflect.ValueOf(v))
			return nil
		}
	case registry.Config:
		// Assign a Config directly so it keeps the current values.
		// Binding it as a struct would skip its unexported fields.
		if dst.Type() == reflect.TypeFor[Config]() {
			dst.Set(reflect.ValueOf(Config(v)))
			return nil
		}
		if objectTarget(dst.Type()) {
			return bindStruct(dst, v)
		}
		return fmt.Errorf("config: %s: expected %s, got object", path, dst.Type())
	case registry.ConfigTemplate:
		if dst.Type() == reflect.TypeFor[Template]() {
			dst.Set(reflect.ValueOf(Template{Config: Config(v.Config)}))
			return nil
		}
	case []string:
		// Check the element type even for an empty source list.
		if dst.Kind() == reflect.Slice && dst.Type().Elem().Kind() == reflect.String {
			return bindList(dst, v, path)
		}
	case []registry.Config:
		if dst.Kind() == reflect.Slice && objectTarget(dst.Type().Elem()) {
			return bindList(dst, v, path)
		}
	case []registry.ConfigTemplate:
		if dst.Kind() == reflect.Slice && dst.Type().Elem() == reflect.TypeFor[Template]() {
			return bindList(dst, v, path)
		}
	case map[string]json.RawMessage:
		if dst.Kind() == reflect.Map && dst.Type().Key().Kind() == reflect.String {
			return bindDict(dst, v, path)
		}
	}
	return fmt.Errorf("config: %s: expected %s, got %T", path, dst.Type(), value)
}

// objectTarget reports whether a Go type can hold a configuration object.
// Even an empty list of objects must reject types such as []time.Time.
func objectTarget(t reflect.Type) bool {
	return t.Kind() == reflect.Struct && t != reflect.TypeFor[Template]() && t != reflect.TypeFor[time.Time]()
}

// bindInteger writes value only if it fits dst's integer type.
// Check the sign first for unsigned types. Converting -1 to uint64
// before checking would turn it into a large positive value.
func bindInteger(dst reflect.Value, value int64, path string) error {
	switch dst.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if !dst.OverflowInt(value) {
			dst.SetInt(value)
			return nil
		}
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		if value >= 0 && !dst.OverflowUint(uint64(value)) {
			dst.SetUint(uint64(value))
			return nil
		}
	default:
		return fmt.Errorf("config: %s: expected %s, got integer", path, dst.Type())
	}
	return fmt.Errorf("config: %s: integer overflows %s", path, dst.Type())
}

// bindList builds a replacement slice and assigns it after every item converts.
// An existing element keeps its skipped fields if the new list has the same
// index. We do not match elements by an ID. New elements start at zero.
func bindList[T any](dst reflect.Value, values []T, path string) error {
	// 1. Make a new slice and copy the items that fit.
	// The old slice stays untouched if a later conversion fails.
	list := reflect.MakeSlice(dst.Type(), len(values), len(values))
	reflect.Copy(list, dst)

	// 2. Convert the items in order.
	// If one fails, include its index in the error.
	for i, value := range values {
		if err := bindValue(list.Index(i), value, fmt.Sprintf("%s.%d", path, i)); err != nil {
			return err
		}
	}

	// 3. Assign the new slice after all items succeed.
	dst.Set(list)
	return nil
}

// bindDict builds a new map with the destination's key and value types.
// Start each entry at zero. If all entries convert, replace the whole map.
// If one fails, leave dst unchanged and report the map's path.
// Do not quote the key or the decoder's message. Either can contain a secret.
func bindDict(dst reflect.Value, values map[string]json.RawMessage, path string) error {
	// 1. Decode each entry into the new map.
	// Report an error without printing the entry's key.
	result := reflect.MakeMapWithSize(dst.Type(), len(values))
	for key, raw := range values {
		item := reflect.New(dst.Type().Elem())
		if err := registry.DecodeDictEntry(raw, item.Interface()); err != nil {
			return fmt.Errorf("config: %s: cannot bind dictionary entry to %s: %w", path, item.Elem().Type(), err)
		}
		result.SetMapIndex(reflect.ValueOf(key).Convert(dst.Type().Key()), item.Elem())
	}

	// 2. Replace the entire map so old keys cannot survive a successful bind.
	dst.Set(result)
	return nil
}
