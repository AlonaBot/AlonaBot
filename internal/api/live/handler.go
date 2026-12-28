package live

import (
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
	"github.com/AlonaBot/AlonaBot/internal/core/tool"
	"github.com/AlonaBot/AlonaBot/internal/core/tracing"
)

// Handler 列出在途调用并按执行身份取消任务。
type Handler struct {
	Router   *router.Router
	Settings *settings.File
	Store    *state.Store
	Tools    *tool.Catalog
	Trace    *tracing.Store
}
