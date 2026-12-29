package preferences

import (
	coreprefs "github.com/AlonaBot/AlonaBot/internal/core/preferences"
	"github.com/AlonaBot/AlonaBot/internal/core/render"
)

// Handler 读取和更新全局设置、下载策略与渲染服务。
type Handler struct {
	Render  *render.Service
	Service *coreprefs.Service
}
