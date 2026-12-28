package config

import (
	"encoding/json"
	"time"

	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
)

// Config lets callers read configuration without changing it.
//
//	limit := c.Config().Int("database.pool.max_connections")
//
// Paths start at the object you are reading. After selecting database,
// read its port with "port", not "database.port". Use the schema's spelling.
// A dot enters a nested object. To read a list item or a template's
// fields, call the corresponding accessor first.
//
// [Config.WithOverrides] is different. Its keys always start at the root,
// so use "database.port" even on the database view.
//
// A zero Config has no fields. An accessor such as String panics if
// the path has an empty segment, the field is missing or the type is wrong.
// [Config.Bind] returns an error instead. Neither reads fields that
// the schema does not declare.
//
// Multiple goroutines may read a Config. They can edit the slices and
// maps returned by the public accessors without changing the original.
//
// A subplugin can save its view when it registers. Do not read it
// until the configuration is ready. A saved subplugin view reads the
// latest configuration on each call, so two calls can see different values.
// One call to Bind uses just one revision, including for any child views.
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
// If no template was selected, [Template.Key] returns an empty string.
// There are no fields to read in that case. An accessor panics if you
// ask for a field. [Config.Bind] reports a missing path instead.
// Check Key before choosing which struct to bind.
// See [Templates].
//
// [Templates]: https://alonabot.github.io/en/docs/reference/config-schema#templates-and-template-lists
type Template struct{ Config }

// String returns a string or text field, including a resolved secret.
// The returned value can contain a secret. Do not put it in logs or errors.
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
// A child keeps the values it had when Object was called.
// If key is missing or not an object, Object panics. For an error
// instead, use [Config.Bind] with the full path from the current view.
// See [Read values].
//
// [Read values]: https://alonabot.github.io/en/docs/tutorial/config#read-values
func (v Config) Object(key string) Config {
	return Config(registry.Config(v).Object(key))
}

// Objects returns views of the list's objects in order.
// Read a field from each item. If a read fails, its path includes the list
// index, as in mirrors.2.url. Reordering the result does not change the
// configuration. Use [Config.Strings] for a list of strings.
func (v Config) Objects(key string) []Config {
	values := registry.Config(v).Objects(key)
	result := make([]Config, len(values))
	for i, value := range values {
		result[i] = Config(value)
	}
	return result
}

// Dict copies the map and the JSON bytes for each entry.
// To look up a key such as "host.example", use it as a map key.
// The dot does not mean a nested object here.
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
// Start with a real configuration view. A zero [Config] panics here
// because there is no document to update.
//
// Keys in overrides start at the root. In the example, the map uses
// "database.port". Read the result with view.Int("port").
// An empty or nil map requests no changes. The schema must allow Profile
// overrides for each key. This call does not run the loader or add defaults.
//
// An invalid key or value returns an error. If the selected child would
// disappear, that also returns an error. This call does not change v
// or the active Profile.
//
// See [Overridable fields].
//
// [Overridable fields]: https://alonabot.github.io/en/docs/advanced/config#overridable-fields
func (v Config) WithOverrides(overrides map[string]json.RawMessage) (Config, error) {
	view, err := registry.Config(v).WithOverrides(overrides)
	return Config(view), err
}

// WithString returns a copy with one string or text field changed. Assign it
// back to the bound list before saving. An empty string clears a secret.
//
//	row, err := settings.Parsers[i].WithString("credential", "")
//	if err != nil { return err }
//	settings.Parsers[i] = row
//
// See [Templates].
//
// [Templates]: https://alonabot.github.io/en/docs/reference/config-schema#templates-and-template-lists
func (t Template) WithString(key, value string) (Template, error) {
	current := registry.ConfigTemplate{Config: registry.Config(t.Config)}
	row, err := current.WithString(key, value)
	return Template{Config(row.Config)}, err
}
