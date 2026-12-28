package logs

import (
	"context"
	"sync"

	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/logging"
	"github.com/AlonaBot/AlonaBot/internal/core/options"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
	"github.com/AlonaBot/AlonaBot/internal/core/tracing"
	"github.com/AlonaBot/AlonaBot/internal/shared/tune"
)

type notifications interface {
	NotifyLogLevel(ctx context.Context, id string, level pb.LogLevel) error
}

// Records 限定管理查询可读取的历史记录与订阅入口。
type Records interface {
	Recent(string) []logging.Record
	Subscribe(context.Context) <-chan logging.Record
}

// Handler 查询日志和调用追踪，并向订阅方推送增量记录。
type Handler struct {
	Development   map[string]*manifest.Manifest
	Levels        *logging.Levels
	Notifications notifications
	Options       *options.Service
	PackageDir    string
	Records       Records
	Settings      *settings.File
	Stopping      <-chan struct{}
	Store         *state.Store
	Trace         *tracing.Store
	TraceEnabled  bool
	Tuning        *tune.Values
	logs          sync.Mutex
}
