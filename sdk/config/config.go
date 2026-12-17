// Package config provides read-only access to plugin and adapter configuration.
//
// # Choosing a view
//
// A plugin reads its base configuration. A handler reads the configuration
// captured for its invocation, including the selected profile's overrides.
// An adapter's start request carries one account's settings, not the plugin's
// settings. Binding a view does not load a different configuration.
//
// Read individual fields by relative path or use [Config.Bind] to read
// several fields from one snapshot. After a hot update, obtain a new view
// or bind the new snapshot from [Change]. The SDK does not update structs
// that a caller has already bound. See [Read values].
//
// # Package layout
//
// The internal registry package prepares and decodes values. values.go exposes
// [Config] and [Template]. [Config.Bind] maps one snapshot to a struct.
// [Change] holds snapshots passed to update handlers. [ProfileOverrides]
// reads the current snapshot of overrides.
//
// [Read values]: https://alonabot.github.io/en/docs/tutorial/config#read-values
package config
