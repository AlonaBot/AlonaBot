// Package config prepares plugin configuration and provides read-only access to its values.
//
// Read fields from [Config], obtained through sdk.Plugin.Config or a handler's
// Config method. [Template] adds the selected template key. A view can be read
// concurrently, and its returned collections can be edited independently.
// See [Read values].
//
// # Package layout
//
// prepare.go runs the loader and corrects the candidate. values.go decodes the
// parsed schema and implements [Config] and [Template]. change.go defines the
// snapshots passed to change handlers. [ProfileOverrides] in profile.go
// reads the current snapshot of overrides.
//
// [Read values]: https://alonabot.github.io/en/docs/tutorial/config#read-values
package config
