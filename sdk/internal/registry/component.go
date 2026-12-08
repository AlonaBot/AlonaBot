package registry

import (
	"context"
	"encoding/json"
	"sync"

	"github.com/AlonaBot/AlonaBot/sdk/errcode"
)

// Translate formats a message from the component's translation snapshot, falling back to Core's default locale.
var Translate = func(ctx context.Context, key string, args ...any) string {
	return FormatTranslation(ctx, nil, "", &sync.Map{}, "", key, args)
}

// DataDir returns the active component's data directory.
var DataDir = func(context.Context) string { panic("plugin session is not ready") }

// PackageDir returns the active component's package directory. Library mode uses an empty path.
var PackageDir = func(context.Context) string { panic("plugin session is not ready") }

// ProfileOverrides returns an independent copy of the active profile overrides.
var ProfileOverrides = func(context.Context) (map[string]map[string]json.RawMessage, error) {
	return nil, errcode.FailedPrecondition.New("plugin session is not ready")
}
