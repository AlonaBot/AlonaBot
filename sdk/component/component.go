// Package component reports the data and package directories of a ready component.
//
// See [Save files].
//
// [Save files]: https://alonabot.github.io/en/docs/tutorial/storage#save-files
package component

import (
	"context"

	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
)

// DataDir returns the persistent data directory for the component that owns ctx.
// Pass a handler or lifecycle context, or one derived from it. A standalone
// bot supplies its directory to adapter Start and callbacks. Component
// processes can use their default Session. A missing ready context panics.
//
// See [Save files].
//
// [Save files]: https://alonabot.github.io/en/docs/tutorial/storage#save-files
func DataDir(ctx context.Context) string { return registry.DataDir(ctx) }

// PackageDir returns the installed package directory or the managed package
// directory for an embedded component with assets. Project tests can use
// the project directory directly.
//
//	file, err := os.Open(filepath.Join(component.PackageDir(ctx), "assets", "help.txt"))
//
// Pass a handler or lifecycle context, or one derived from it. Ordinary builds
// without assets return an empty path. A standalone Bot always returns an empty path.
// Calling before readiness panics.
//
// See [Read assets from the plugin].
//
// [Read assets from the plugin]: https://alonabot.github.io/en/docs/advanced/publish#read-assets-from-the-plugin
func PackageDir(ctx context.Context) string { return registry.PackageDir(ctx) }
