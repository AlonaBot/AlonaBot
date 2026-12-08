// Package config prepares plugin configuration and provides read-only access to its values.
//
// Read fields from [Values], obtained through sdk.Plugin.Config or a handler's
// Config method. [Template] adds the selected template key. A view can be read
// concurrently, and its returned collections can be edited independently.
// See [Read values].
//
// [Prepare] runs a [Loader], applies the schema and returns [Prepared] for the
// SDK or callers preparing configuration outside the plugin lifecycle.
// [ProfileOverrides] reads the current snapshot of overrides.
//
// [Read values]: https://alonabot.github.io/en/docs/tutorial/config#read-values
package config
