// Package component reports the data and package directories of a ready component.
package component

import (
	"context"

	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
)

// DataDir returns the persistent data directory for the component that owns ctx.
// Pass a handler or lifecycle context, or one derived from it. Standalone
// components can use the default session. Calling before readiness panics.
func DataDir(ctx context.Context) string { return registry.DataDir(ctx) }

// PackageDir returns the installed package directory. It is empty in library mode. Calling before readiness panics.
func PackageDir(ctx context.Context) string { return registry.PackageDir(ctx) }
