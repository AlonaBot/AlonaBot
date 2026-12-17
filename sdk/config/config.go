// Package config provides read-only access to plugin and adapter configuration.
//
// Read fields from [Config] on a plugin, a handler context or an adapter's
// start request. [Template] adds the selected template key. A view can be read
// concurrently, and its returned collections can be edited independently.
// See [Read values].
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
