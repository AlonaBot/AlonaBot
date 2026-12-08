package config

import (
	"context"
	"encoding/json"

	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
)

// ProfileOverrides returns a copy of the plugin's current overrides by profile ID and field path.
//
//	overrides, err := config.ProfileOverrides(ctx)
//
// A plugin with no config snapshot returns an empty map. Without a plugin
// session, the call returns FAILED_PRECONDITION.
//
// See [Configuration profiles].
//
// [Configuration profiles]: https://alonabot.github.io/en/docs/advanced/profiles
func ProfileOverrides(ctx context.Context) (map[string]map[string]json.RawMessage, error) {
	return registry.ProfileOverrides(ctx)
}
