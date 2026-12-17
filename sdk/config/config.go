// Package config provides read-only access to plugin and adapter configuration.
//
// # Choosing a view
//
// A plugin reads its base settings, before any Profile overrides.
// A handler reads the settings chosen when its call started.
// These include the overrides for that call's Profile.
//
// An adapter starts with settings for one account, not the adapter's
// plugin settings. Binding reads only the view that you give it.
//
// Read one field by its path or pass a struct to [Config.Bind] to read
// several together. After an update, bind the new view or use [Change.New].
// The SDK does not update a struct you already filled. See [Read values].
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
