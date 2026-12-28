package build

import (
	"net/http"
	"sync"

	"github.com/AlonaBot/AlonaBot/internal/core/github"
	"github.com/AlonaBot/AlonaBot/internal/core/lifecycle"
	"github.com/AlonaBot/AlonaBot/internal/core/packages"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"
	"github.com/AlonaBot/AlonaBot/internal/shared/tune"
)

// Builder 负责组件源码构建与工具链维护。
type Builder struct {
	BuildEnvironment map[string]string
	lock             sync.Mutex
	Gate             *lifecycle.Gate
	GitHub           *github.Client
	HTTPClient       *http.Client
	Limits           packages.Limits
	PackageDir       string
	Settings         *settings.File
	Tuning           *tune.Values
}
