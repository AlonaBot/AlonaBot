package tasks

import (
	"github.com/AlonaBot/AlonaBot/internal/core/tasks"
)

// Handler 查询后台任务进度并受理取消和删除请求。
type Handler struct {
	Tasks *tasks.Pool
}
