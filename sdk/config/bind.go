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
	configTag = "config"
	skipField = "-"
)

// Bind fills the exported fields of a struct from one snapshot of the current view.
//
//	var settings struct {
//		Host string `config:"database.host"`
//		Port uint16 `config:"database.port"`
//	}
//	if err := c.Config().Bind(&settings); err != nil {
//		return err
//	}
//
// dst must be a non-nil pointer to a struct. Fields use their config tag,
// then the name in their json tag, then the field name in snake_case.
// Paths are relative to this view and may only cross objects. Unexported
// fields and fields named "-" by a tag keep their values.
//
// If any path or conversion fails, Bind returns an error without changing
// dst. The SDK does not retain dst. Bind again to read a newer snapshot.
//
// See [Read values].
//
// [Read values]: https://alonabot.github.io/en/docs/tutorial/config#read-values
func (v Config) Bind(dst any) error {
	target := reflect.ValueOf(dst)
	if target.Kind() != reflect.Pointer || target.IsNil() || target.Elem().Kind() != reflect.Struct {
		return fmt.Errorf("config: expected a non-nil pointer to a struct, got %T", dst)
	}

	// 1. Preserve skipped fields in a private copy. Bind collections into new storage.
	next := reflect.New(target.Elem().Type()).Elem()
	next.Set(target.Elem())
	if err := bindStruct(next, registry.Config(v).Snapshot()); err != nil {
		return err
	}

	// 2. Publish the result only after every field has been converted.
	target.Elem().Set(next)
	return nil
}

// bindStruct reads the requested fields relative to one resolved object or template.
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

// fieldPath prefers the explicit config path over a JSON name or an inferred name.
func fieldPath(field reflect.StructField) string {
	if path, ok := field.Tag.Lookup(configTag); ok {
		return path
	}
	if name, _, _ := strings.Cut(field.Tag.Get("json"), ","); name != "" {
		return name
	}

	// Keep acronyms together but split the last capital before a lowercase letter.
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

// bindValue converts one prepared value without routing typed fields through JSON.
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
		if dst.Type() == reflect.TypeOf(v) {
			dst.Set(reflect.ValueOf(v))
			return nil
		}
	case registry.Config:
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

// objectTarget accepts structs and Config views but not the other structured configuration types.
func objectTarget(t reflect.Type) bool {
	return t.Kind() == reflect.Struct && t != reflect.TypeFor[Template]() && t != reflect.TypeFor[time.Time]()
}

// bindInteger checks the actual destination width before signed or unsigned assignment.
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

// bindList keeps skipped fields at matching indices without mutating the old backing array.
func bindList[T any](dst reflect.Value, values []T, path string) error {
	list := reflect.MakeSlice(dst.Type(), len(values), len(values))
	reflect.Copy(list, dst)
	for i, value := range values {
		if err := bindValue(list.Index(i), value, fmt.Sprintf("%s.%d", path, i)); err != nil {
			return err
		}
	}
	dst.Set(list)
	return nil
}

// bindDict decodes each entry directly into its target. Decoder errors can
// include the input, so diagnostics omit dictionary keys and values.
func bindDict(dst reflect.Value, values map[string]json.RawMessage, path string) error {
	result := reflect.MakeMapWithSize(dst.Type(), len(values))
	for key, raw := range values {
		item := reflect.New(dst.Type().Elem())
		if err := registry.DecodeDictEntry(raw, item.Interface()); err != nil {
			return fmt.Errorf("config: %s: cannot bind dictionary entry to %s: %w", path, item.Elem().Type(), err)
		}
		result.SetMapIndex(reflect.ValueOf(key).Convert(dst.Type().Key()), item.Elem())
	}
	dst.Set(result)
	return nil
}
