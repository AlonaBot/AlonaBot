package logs

import (
	"context"

	"github.com/AlonaBot/AlonaBot/internal/core/logging"
	logadmin "github.com/AlonaBot/AlonaBot/internal/core/logging/admin"
	"github.com/AlonaBot/AlonaBot/internal/core/options"
	"github.com/AlonaBot/AlonaBot/internal/core/tracing"
	"github.com/AlonaBot/AlonaBot/internal/shared/tune"
)

// Records 限定管理查询可读取的历史记录与订阅入口。
type Records interface {
	Recent(string) []logging.Record
	Subscribe(context.Context) <-chan logging.Record
}

// Handler 查询日志和调用追踪，并向订阅方推送增量记录。
type Handler struct {
	Admin        *logadmin.Service
	Options      *options.Service
	Records      Records
	Stopping     <-chan struct{}
	Trace        *tracing.Store
	TraceEnabled bool
	Tuning       *tune.Values
}
