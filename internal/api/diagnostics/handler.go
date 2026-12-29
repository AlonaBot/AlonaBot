package diagnostics

import corediagnostics "github.com/AlonaBot/AlonaBot/internal/core/diagnostics"

// Handler 收集运行信息并流式返回脱敏的诊断归档。
type Handler struct {
	Service *corediagnostics.Service
}
