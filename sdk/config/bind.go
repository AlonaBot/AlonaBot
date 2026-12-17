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

// Bind fills the exported fields of a struct from one snapshot of this view.
//
//	var settings struct {
//		Host string `config:"database.host"`
//		Port uint16 `config:"database.port"`
//	}
//	if err := c.Config().Bind(&settings); err != nil {
//		return err
//	}
//
// Bind returns an error unless dst is a non-nil pointer to a struct.
// Declare only the fields you need. A config tag overrides the name in a
// json tag, which overrides the snake_case field name. A "-" skips the
// field. Multiple fields may read the same path if each accepts its value.
// All paths start at this view (see [Config]).
//
// Strings and booleans may use named types. Integers must fit their signed
// or unsigned destination. A float32 must represent the float64 value
// exactly. Use a two-element array for range bounds, time.Time for dates
// and timestamps, and time.Duration for a time of day.
//
// Use a struct or [Config] for an object and [Template] for a template.
// For a list, use a slice of the corresponding string, object or template
// type. A dictionary requires a string-keyed map whose values can
// round-trip through JSON without loss.
// Use map[string]json.RawMessage to retain arbitrary entries.
//
// On a missing path or incompatible value, Bind reports the path and
// destination type and leaves dst unchanged. Unexported and skipped fields
// keep their values, including at matching indices in a list of structs.
// Bound collections do not share writable storage with the snapshot.
//
// Bind resolves a lazy subplugin view once, even when dst retains nested
// views. It does not retain dst. After a hot update, bind the new view
// or read the lazy view again. Synchronize access to dst if other
// goroutines also use it.
//
// See [Read values].
//
// [Read values]: https://alonabot.github.io/en/docs/tutorial/config#read-values
func (v Config) Bind(dst any) error {
	target := reflect.ValueOf(dst)
	if target.Kind() != reflect.Pointer || target.IsNil() || target.Elem().Kind() != reflect.Struct {
		return fmt.Errorf("config: expected a non-nil pointer to a struct, got %T", dst)
	}

	// 1. Seed a private copy with the destination's current values so
	// skipped fields survive. Converters replace, not reuse, collections.
	next := reflect.New(target.Elem().Type()).Elem()
	next.Set(target.Elem())

	// 2. Convert all requested fields from the same revision. Resolve a
	// lazy view here, not in each field lookup or recursion.
	if err := bindStruct(next, registry.Config(v).Snapshot()); err != nil {
		return err
	}

	// 3. Publish the result only after the last conversion succeeds.
	target.Elem().Set(next)
	return nil
}

// bindStruct fills a writable struct from an already resolved view.
// It visits exported fields in declaration order without consuming paths.
// On the first error, the caller must discard the partially filled copy.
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
// An explicit config tag is literal, including an empty path that lookup
// will reject. An unnamed json tag such as ",omitempty" still uses the
// inferred field name; encoding options never affect config reads.
func fieldPath(field reflect.StructField) string {
	// 1. Respect explicit names before inferring one. An empty config tag
	// is an invalid path, not a request to fall back to the field name.
	if path, ok := field.Tag.Lookup(configTag); ok {
		return path
	}
	if name, _, _ := strings.Cut(field.Tag.Get("json"), ","); name != "" {
		return name
	}

	// 2. Infer a snake_case key. Split before the last capital in a run
	// followed by lowercase, so URLValue becomes url_value.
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

// bindValue writes one prepared value to the caller's scratch destination.
// path includes the parent view and any list indices for diagnostics.
// Mismatch errors identify types, not values that might contain secrets.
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
		// Apply the scalar width and precision checks to each bound.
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
		// Keep time of day distinct from int64 despite its underlying type.
		if dst.Type() == reflect.TypeOf(v) {
			dst.Set(reflect.ValueOf(v))
			return nil
		}
	case registry.Config:
		// Preserve the resolved view itself when requested. Recursing into
		// its unexported fields would silently leave a zero Config.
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

// objectTarget accepts structs and Config views as object destinations.
// Exclude the SDK's other structured values even for empty object lists,
// where no element would reach bindValue to report the mismatch.
func objectTarget(t reflect.Type) bool {
	return t.Kind() == reflect.Struct && t != reflect.TypeFor[Template]() && t != reflect.TypeFor[time.Time]()
}

// bindInteger assigns value only if it fits dst's actual integer width.
// Check the sign before converting to uint64: conversion alone would accept
// a negative input as a large unsigned value.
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

// bindList replaces dst with a new slice only after every element converts.
// Copying the overlapping prefix preserves skipped struct fields by position,
// not by an application-specific ID. New elements start at their zero value.
func bindList[T any](dst reflect.Value, values []T, path string) error {
	// 1. Seed the new elements without reusing the caller's backing array.
	list := reflect.MakeSlice(dst.Type(), len(values), len(values))
	reflect.Copy(list, dst)

	// 2. Convert in order so a failure identifies the first invalid index.
	for i, value := range values {
		if err := bindValue(list.Index(i), value, fmt.Sprintf("%s.%d", path, i)); err != nil {
			return err
		}
	}

	// 3. Publish the replacement only after the entire list converts.
	dst.Set(list)
	return nil
}

// bindDict replaces dst with a fresh map of the declared key and value
// types. Each entry starts at its zero value; absent keys are not retained.
// On failure, leave dst unchanged and identify only the dictionary path
// and target type. Both keys and JSON decoder messages may contain secrets.
func bindDict(dst reflect.Value, values map[string]json.RawMessage, path string) error {
	// 1. Decode each entry into new storage without exposing its key on error.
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
