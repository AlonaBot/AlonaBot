package config

import (
	"context"
	"encoding/json"

	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
)

// ProfileOverrides 返回插件各 Profile 的覆盖副本；后续通知只影响下一次读取。
func ProfileOverrides(ctx context.Context) (map[string]map[string]json.RawMessage, error) {
	return registry.ProfileOverrides(ctx)
}
