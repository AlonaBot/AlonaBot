package config

import (
	"encoding/json"
	"time"

	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
)

// Config provides read-only access to prepared configuration. Reads may run
// concurrently. Collections returned by accessors can be edited independently.
// Field paths are relative to this view. Dots descend through objects only;
// select list elements and templates before reading their fields.
// Reading an undeclared key or using the wrong accessor panics with its dotted
// path. [Config.Bind] returns mapping errors instead.
type Config registry.Config

// Template holds the selected template key and a read-only view of its fields. Key is empty when no template is selected.
// Reading fields from an unselected template panics with a direct accessor;
// [Config.Bind] reports the missing path instead.
type Template struct{ Config }

// String returns a string or text field, including the resolved value of a secret.
func (v Config) String(key string) string {
	return registry.Config(v).String(key)
}

// Int returns an int field with full int64 precision.
func (v Config) Int(key string) int64 {
	return registry.Config(v).Int(key)
}

// Float returns a finite float field.
func (v Config) Float(key string) float64 {
	return registry.Config(v).Float(key)
}

// IntRange returns the inclusive bounds of the integer range named by key.
// A missing key or wrong type panics with the full field path.
//
//	read := func(v config.Config) (int64, int64) { return v.IntRange("length") }
//
// See https://alonabot.github.io/docs/reference/config-schema
func (v Config) IntRange(key string) (low, high int64) {
	return registry.Config(v).IntRange(key)
}

// FloatRange returns the inclusive bounds of the floating-point range named by key.
// A missing key or wrong type panics with the full field path.
//
//	read := func(v config.Config) (float64, float64) { return v.FloatRange("ratio") }
//
// See https://alonabot.github.io/docs/reference/config-schema
func (v Config) FloatRange(key string) (low, high float64) {
	return registry.Config(v).FloatRange(key)
}

// Date returns the date named by key at midnight UTC, or the zero time when empty.
// A missing key or wrong type panics with the full field path.
//
//	read := func(v config.Config) time.Time { return v.Date("start") }
//
// See https://alonabot.github.io/docs/reference/config-schema
func (v Config) Date(key string) time.Time {
	return registry.Config(v).Date(key)
}

// DateTime returns the instant named by key with its RFC 3339 offset, or the zero time when empty.
// A missing key or wrong type panics with the full field path.
//
//	read := func(v config.Config) time.Time { return v.DateTime("deadline") }
//
// See https://alonabot.github.io/docs/reference/config-schema
func (v Config) DateTime(key string) time.Time {
	return registry.Config(v).DateTime(key)
}

// TimeOfDay returns the duration since midnight for key, or zero when empty.
// A missing key or wrong type panics with the full field path.
//
//	read := func(v config.Config) time.Duration { return v.TimeOfDay("remind_at") }
//
// See https://alonabot.github.io/docs/reference/config-schema
func (v Config) TimeOfDay(key string) time.Duration {
	return registry.Config(v).TimeOfDay(key)
}

// Bool returns a bool field.
func (v Config) Bool(key string) bool {
	return registry.Config(v).Bool(key)
}

// Strings returns a copy of a list declared without items.
func (v Config) Strings(key string) []string {
	return registry.Config(v).Strings(key)
}

// Object returns the view of an object field's items.
func (v Config) Object(key string) Config {
	return Config(registry.Config(v).Object(key))
}

// Objects returns a copy of the list of read-only object views.
func (v Config) Objects(key string) []Config {
	values := registry.Config(v).Objects(key)
	result := make([]Config, len(values))
	for i, value := range values {
		result[i] = Config(value)
	}
	return result
}

// Dict returns a copy of a dict, including independent copies of each raw JSON value.
func (v Config) Dict(key string) map[string]json.RawMessage {
	return registry.Config(v).Dict(key)
}

// Template returns a template field. If none is selected, its Key is empty.
func (v Config) Template(key string) Template {
	return Template{Config: Config(registry.Config(v).Template(key).Config)}
}

// TemplateList returns a copy of the list of selected templates.
func (v Config) TemplateList(key string) []Template {
	values := registry.Config(v).TemplateList(key)
	result := make([]Template, len(values))
	for i, value := range values {
		result[i] = Template{Config: Config(value.Config)}
	}
	return result
}

// Key returns the selected template key, or an empty string if none was selected.
func (t Template) Key() string {
	return registry.ConfigTemplate{Config: registry.Config(t.Config)}.Key()
}

// WithOverrides returns a new view with the supplied overrides applied to its root configuration.
//
//	view, err := c.Config().WithOverrides(map[string]json.RawMessage{"limit": json.RawMessage(`20`)})
//
// Use full dotted paths to fields declared with profile: true, even on a nested
// view. The call requires a prepared Config and returns to the same view path. Override values
// are validated without running the loader or filling new defaults. Invalid
// paths or values return an error.
func (v Config) WithOverrides(overrides map[string]json.RawMessage) (Config, error) {
	view, err := registry.Config(v).WithOverrides(overrides)
	return Config(view), err
}
