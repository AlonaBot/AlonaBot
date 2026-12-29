package packages

import (
	"context"
	"sync"

	components "github.com/AlonaBot/AlonaBot/internal/core/component"
	"github.com/AlonaBot/AlonaBot/internal/core/lifecycle"
	"github.com/AlonaBot/AlonaBot/internal/core/packages"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"
	"github.com/AlonaBot/AlonaBot/internal/core/tasks"
)

// HTTPHandler 将安装、启停、休眠与静态资源请求交给各自的组件操作，管理页面会话。
type HTTPHandler struct {
	Assets       *components.Assets
	Installer    *components.Installer
	Inventory    *components.Inventory
	Lifecycle    *components.Lifecycle
	Sleep        *components.Sleep
	Reload       func(context.Context, string, bool) error
	Gate         *lifecycle.Gate
	Limits       packages.Limits
	PackageDir   string
	Settings     *settings.File
	Tasks        *tasks.Pool
	pageSessions sync.Map
}
