package preferences

import (
	coreprefs "github.com/AlonaBot/AlonaBot/internal/core/preferences"
)

// Handler 读取和更新全局设置与下载策略。
type Handler struct {
	Service *coreprefs.Service
}
