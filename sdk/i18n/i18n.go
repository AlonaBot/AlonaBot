// Package i18n formats messages from the component's translation catalog.
//
// See [Translations].
//
// [Translations]: https://alonabot.github.io/en/docs/advanced/i18n
package i18n

import (
	"context"

	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
)

// T formats a translated message using the Core default locale and then en-US.
//
//	text := i18n.T(ctx, "welcome", "name", "Ada")
//
// Pass the component's handler or lifecycle context. args alternates string
// placeholder names and values, which are formatted with fmt.Sprint. A missing
// message falls back to key. Calls can run before business RPC is ready.
func T(ctx context.Context, key string, args ...any) string {
	return registry.Translate(ctx, key, args...)
}
