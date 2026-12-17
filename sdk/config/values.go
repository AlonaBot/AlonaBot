package config

import (
	"encoding/json"
	"time"

	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
)

// Config provides concurrent, read-only access to prepared configuration.
//
//	limit := c.Config().Int("database.pool.max_connections")
//
// Paths are relative to this view and preserve the exact spelling of
// schema keys. Dots descend through objects only. Select a list element
// or a template before reading its fields. [Config.WithOverrides] is the
// exception: it always takes paths from the root.
//
// The zero value declares no fields. Direct accessors panic on an empty
// path segment, an unknown field or a type mismatch. [Config.Bind]
// returns an error for these mapping failures instead. Neither API grants
// access to undeclared fields, even if they appear in the original JSON.
//
// A subplugin may save a lazy view during registration, but reading it
// before preparation panics. Separate reads on that view can see different
// revisions. One Bind call and any child views it returns stay on a single
// revision. Callers own the collections returned by public accessors.
//
// See [Read values].
//
// [Read values]: https://alonabot.github.io/en/docs/tutorial/config#read-values
type Config registry.Config

// Template is the selection key and field view of one template entry.
//
//	provider := c.Config().Template("provider")
//	if provider.Key() == "local" {
//		return provider.String("path")
//	}
//
// An unselected template has an empty [Template.Key] and no fields.
// A direct read then panics; binding a field returns a path error instead.
// Select the destination type by key before calling [Config.Bind].
// See [Templates].
//
// [Templates]: https://alonabot.github.io/en/docs/reference/config-schema#templates
type Template struct{ Config }

// String returns a string or text field, including a resolved secret.
// The value is not redacted; do not include secrets in logs or errors.
func (v Config) String(key string) string {
	return registry.Config(v).String(key)
}

// Int returns a scalar integer without passing it through float64.
// Use [Config.IntRange] for a pair of bounds, even when the bounds match.
func (v Config) Int(key string) int64 {
	return registry.Config(v).Int(key)
}

// Float returns a finite scalar. Use [Config.FloatRange] for a range.
func (v Config) Float(key string) float64 {
	return registry.Config(v).Float(key)
}

// IntRange returns the inclusive lower and upper integer bounds.
//
//	low, high := c.Config().IntRange("length")
//
// The field must be an integer range, not a scalar or a two-item list.
// See [Config] for path and panic behavior and [Field types] for the schema.
//
// [Field types]: https://alonabot.github.io/en/docs/reference/config-schema#types
func (v Config) IntRange(key string) (low, high int64) {
	return registry.Config(v).IntRange(key)
}

// FloatRange returns the inclusive lower and upper floating-point bounds.
//
//	low, high := c.Config().FloatRange("ratio")
//
// The field must be a floating-point range, not a scalar.
// See [Config] for path and panic behavior and [Field types] for the schema.
//
// [Field types]: https://alonabot.github.io/en/docs/reference/config-schema#types
func (v Config) FloatRange(key string) (low, high float64) {
	return registry.Config(v).FloatRange(key)
}

// Date returns the date at midnight UTC.
//
//	start := c.Config().Date("start")
//
// An empty date returns the zero time. Use [Config.DateTime] for a timestamp.
// See [Config] for path and panic behavior and [Field types] for the schema.
//
// [Field types]: https://alonabot.github.io/en/docs/reference/config-schema#types
func (v Config) Date(key string) time.Time {
	return registry.Config(v).Date(key)
}

// DateTime returns the timestamp with its RFC 3339 offset.
//
//	deadline := c.Config().DateTime("deadline")
//
// An empty timestamp returns the zero time.
// See [Config] for path and panic behavior and [Field types] for the schema.
//
// [Field types]: https://alonabot.github.io/en/docs/reference/config-schema#types
func (v Config) DateTime(key string) time.Time {
	return registry.Config(v).DateTime(key)
}

// TimeOfDay returns the duration since midnight.
//
//	reminder := c.Config().TimeOfDay("remind_at")
//
// Both an empty value and midnight return zero. No date or zone is implied.
// See [Config] for path and panic behavior and [Field types] for the schema.
//
// [Field types]: https://alonabot.github.io/en/docs/reference/config-schema#types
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

// Object returns a child view rooted at key in the current snapshot.
//
//	pool := c.Config().Object("database.pool")
//	limit := pool.Int("max_connections")
//
// The child keeps its revision even if the parent is a lazy view.
// A missing or non-object key panics. To report a missing parent as an
// error, use [Config.Bind] on the parent with a dotted field tag.
// See [Read values].
//
// [Read values]: https://alonabot.github.io/en/docs/tutorial/config#read-values
func (v Config) Object(key string) Config {
	return Config(registry.Config(v).Object(key))
}

// Objects returns object views in list order. Each view has its own
// relative paths, including the list index in diagnostics. Reordering the
// returned slice does not change the snapshot. Use [Config.Strings] for
// a list declared without items.
func (v Config) Objects(key string) []Config {
	values := registry.Config(v).Objects(key)
	result := make([]Config, len(values))
	for i, value := range values {
		result[i] = Config(value)
	}
	return result
}

// Dict returns independent copies of the map and each raw JSON value.
// Look up arbitrary keys on the map itself; dots in dictionary keys are
// not object path separators.
func (v Config) Dict(key string) map[string]json.RawMessage {
	return registry.Config(v).Dict(key)
}

// Template returns a template field. If none is selected, its Key is empty.
func (v Config) Template(key string) Template {
	return Template{Config: Config(registry.Config(v).Template(key).Config)}
}

// TemplateList returns a copy of the selections in list order.
// Entries may use different templates; check [Template.Key] on each one.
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

// WithOverrides returns this view in a new snapshot with profile overrides.
//
//	db := c.Config().Object("database")
//	view, err := db.WithOverrides(map[string]json.RawMessage{
//		"database.port": json.RawMessage("5432"),
//	})
//
// Use a prepared view; the zero [Config] has no root and panics here.
// Keys in overrides start at the root even when v is nested. Read the
// result with the same relative paths as v. A nil or empty map requests
// no changes. Only fields marked for profile overrides can be replaced.
// Validation does not invoke the loader or fill new defaults.
//
// Invalid paths or values, or a missing child after the update, return an
// error and no usable view. Neither the source snapshot nor the active
// profile is modified.
//
// See [Overridable fields].
//
// [Overridable fields]: https://alonabot.github.io/en/docs/advanced/profiles#declare-overridable-fields
func (v Config) WithOverrides(overrides map[string]json.RawMessage) (Config, error) {
	view, err := registry.Config(v).WithOverrides(overrides)
	return Config(view), err
}
