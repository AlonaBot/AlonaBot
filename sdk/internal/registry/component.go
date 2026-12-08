package registry

import (
	"context"
	"encoding/json"
	"sync"

	"github.com/AlonaBot/AlonaBot/internal/componentresources"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
)

// Translate formats a message from the component's translation snapshot, falling back to Core's default locale.
var Translate = func(ctx context.Context, key string, args ...any) string {
	return FormatTranslation(ctx, nil, "", &sync.Map{}, "", key, args)
}

// DataDir returns the active component's data directory.
func DataDir(ctx context.Context) string {
	if directory, ok := ctx.Value(componentDirectoryKey{}).(string); ok {
		return directory
	}
	return SessionDataDir(ctx)
}

// SessionDataDir resolves the directory through the SDK Session when ctx has no local directory.
var SessionDataDir = func(context.Context) string { panic("plugin session is not ready") }

// PackageDir returns the active component's package directory. A standalone bot uses an empty path.
func PackageDir(ctx context.Context) string {
	if ctx.Value(componentDirectoryKey{}) != nil {
		return ""
	}
	return SessionPackageDir(ctx)
}

// SessionPackageDir resolves the installed package through the SDK Session.
var SessionPackageDir = func(context.Context) string { panic("plugin session is not ready") }

// ProfileOverrides returns an independent copy of the active profile overrides.
var ProfileOverrides = func(context.Context) (map[string]map[string]json.RawMessage, error) {
	return nil, errcode.FailedPrecondition.New("plugin session is not ready")
}

// ComponentMetadata reads the private resource fields of a component.Metadata.
var ComponentMetadata func(any) componentresources.Metadata

type componentDirectoryKey struct{}

// WithComponentDirectory associates a standalone adapter directory with its callbacks.
func WithComponentDirectory(ctx context.Context, directory string) context.Context {
	return context.WithValue(ctx, componentDirectoryKey{}, directory)
}
