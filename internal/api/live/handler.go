package live

import (
	"github.com/AlonaBot/AlonaBot/internal/core/agenttask"
)

// Handler 列出在途调用并按执行身份取消任务。
type Handler struct {
	Service *agenttask.Service
}
