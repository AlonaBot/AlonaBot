package component

import (
	"context"
	"sync"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/adapter"
	"github.com/AlonaBot/AlonaBot/internal/core/build"
	"github.com/AlonaBot/AlonaBot/internal/core/component/catalog"
	"github.com/AlonaBot/AlonaBot/internal/core/github"
	"github.com/AlonaBot/AlonaBot/internal/core/lifecycle"
	"github.com/AlonaBot/AlonaBot/internal/core/packages"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/shared/concurrent"
)

type instanceControl interface {
	ForgetInstance(ctx context.Context, id, instance string) error
}

type changes interface {
	Update(ctx context.Context, id string, staged *packages.Staged, manualMigrationApproved bool) error
	Rollback(ctx context.Context, id, generation string, manualMigrationApproved bool) error
}

type process interface {
	Enable(ctx context.Context, id string) error
	RestartManaged(ctx context.Context, id string) error
	StopManaged(ctx context.Context, id string, reason pb.StopReason) error
}

type queue interface {
	Do(ctx context.Context, apply func(context.Context) error) error
}

// Archives 下载和预检组件归档，暂存目录由调用方接管。
type Archives struct {
	GitHub     *github.Client
	Limits     packages.Limits
	PackageDir string
}

// Inventory 汇总安装状态、页面和可用更新，按归档身份缓存随附版本的声明。
type Inventory struct {
	Catalog          *catalog.Reader
	Locks            *concurrent.KeyedLock[string]
	State            func(string) string
	Archives         *Archives
	BundledPackages  string
	bundledManifests sync.Map
}

// Installer 在目录锁和逐组件锁下登记安装、替换程序或回滚代次。
type Installer struct {
	Store        *component.Store
	Catalog      *catalog.Reader
	CatalogLock  *sync.Mutex
	Locks        *concurrent.KeyedLock[string]
	InstanceLock *sync.Mutex
	Settings     *settings.File
	Gate         *lifecycle.Gate
	Builder      *build.Builder
	Archives     *Archives
	Changes      changes
	Inventory    *Inventory
	Lifecycle    *Lifecycle
}

// Lifecycle 协调组件启停、版本固定和卸载时的持久化与实例清理。
type Lifecycle struct {
	Store           *state.Store
	Catalog         *catalog.Reader
	CatalogLock     *sync.Mutex
	Locks           *concurrent.KeyedLock[string]
	InstanceLock    *sync.Mutex
	Settings        *settings.File
	Gate            *lifecycle.Gate
	State           func(string) string
	Adapters        *adapter.Registry
	InstanceControl instanceControl
	Process         process
	Queue           queue
	RemoveRoutes    func(string)
	Ready           func(string)
}
