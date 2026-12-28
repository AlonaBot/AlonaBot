package edit

import (
	"context"
	"encoding/json"
	"sync"

	"github.com/AlonaBot/AlonaBot/internal/core/adminauth"
	"github.com/AlonaBot/AlonaBot/internal/core/config/apply"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
	"github.com/AlonaBot/AlonaBot/internal/core/tool"
	"github.com/AlonaBot/AlonaBot/internal/shared/concurrent"
)

type projection interface {
	CodeConfig(id string) json.RawMessage
}

type notifications interface {
	NotifyProfileOverrides(ctx context.Context, id string) error
}

// Editor 负责配置文件的覆盖写入和发布。
type Editor struct {
	AdminGrants         *adminauth.PageGrants
	CancelAgentProfile  func(pluginID, profileID string)
	Config              *apply.Editor
	Locks               *concurrent.KeyedLock[string]
	Notifications       notifications
	Projection          projection
	Router              *router.Router
	Settings            *settings.File
	Store               *state.Store
	Tools               *tool.Catalog
	profileReplacements sync.Map
}
