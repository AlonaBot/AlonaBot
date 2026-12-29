package live

import (
	coreexec "github.com/AlonaBot/AlonaBot/internal/core/execution"
)

// Handler 列出在途调用并按执行身份取消任务。
type Handler struct {
	Service *coreexec.Service
}
