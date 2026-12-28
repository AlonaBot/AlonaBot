package jobs

import (
	"github.com/AlonaBot/AlonaBot/internal/core/component/catalog"
	"github.com/AlonaBot/AlonaBot/internal/core/scheduler"
	"github.com/AlonaBot/AlonaBot/internal/shared/concurrent"
)

// Handler 列出计划任务并修改暂停状态。
type Handler struct {
	Catalog   *catalog.Reader
	Locks     *concurrent.KeyedLock[string]
	Scheduler *scheduler.Scheduler
}
