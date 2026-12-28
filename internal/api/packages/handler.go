package packages

import (
	"context"
	"io/fs"
	"sync"

	components "github.com/AlonaBot/AlonaBot/internal/core/component"
	"github.com/AlonaBot/AlonaBot/internal/core/component/catalog"
	"github.com/AlonaBot/AlonaBot/internal/core/lifecycle"
	"github.com/AlonaBot/AlonaBot/internal/core/packages"
	"github.com/AlonaBot/AlonaBot/internal/core/policy"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/core/tasks"
	"github.com/AlonaBot/AlonaBot/internal/shared/adminapi"
	"github.com/AlonaBot/AlonaBot/internal/shared/concurrent"
)

// Handler 将安装、启停和休眠请求交给各自的组件操作，管理页面会话。
type Handler struct {
	Catalog          *catalog.Reader
	CatalogLock      *sync.Mutex
	Installer        *components.Installer
	Inventory        *components.Inventory
	Lifecycle        *components.Lifecycle
	Sleep            *components.Sleep
	Reload           func(context.Context, string, bool) error
	DevelopmentWebUI fs.FS
	Gate             *lifecycle.Gate
	Limits           packages.Limits
	Locks            *concurrent.KeyedLock[string]
	PackageDir       string
	Policy           *policy.Policy
	Settings         *settings.File
	SleepPolicy      func(ctx context.Context, in component.Install) (adminapi.SleepPolicy, error)
	Store            *state.Store
	Tasks            *tasks.Pool
	pageSessions     sync.Map
}
