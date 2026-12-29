package usage

import (
	coreusage "github.com/AlonaBot/AlonaBot/internal/core/usage"
)

// Handler 按统计窗口返回资源用量。
type Handler struct {
	Service *coreusage.Service
}
