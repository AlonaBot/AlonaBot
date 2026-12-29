package system

import (
	"time"

	"github.com/AlonaBot/AlonaBot/internal/core/lifecycle"
	"github.com/AlonaBot/AlonaBot/internal/core/selfupdate"
	"github.com/AlonaBot/AlonaBot/internal/core/telemetry"
)

// Handler 报告 Core 状态并受理升级、重启、停机与存储清理请求。
type Handler struct {
	Updater   *selfupdate.Updater
	CoreInfo  func() (version, listen string, startedAt time.Time)
	Gate      *lifecycle.Gate
	Host      CoreLifecycle
	Telemetry *telemetry.Sampler
	Storage   Storage
}
