package app

import (
	"context"
	"io/fs"
	"path/filepath"
	"sync"

	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	"github.com/AlonaBot/AlonaBot/internal/core/auth"
	"github.com/AlonaBot/AlonaBot/internal/core/build"
	componentops "github.com/AlonaBot/AlonaBot/internal/core/component"
	"github.com/AlonaBot/AlonaBot/internal/core/component/catalog"
	"github.com/AlonaBot/AlonaBot/internal/core/config/apply"
	"github.com/AlonaBot/AlonaBot/internal/core/github"
	"github.com/AlonaBot/AlonaBot/internal/core/lifecycle"
	"github.com/AlonaBot/AlonaBot/internal/core/packages"
	"github.com/AlonaBot/AlonaBot/internal/core/profile/edit"
	"github.com/AlonaBot/AlonaBot/internal/shared/concurrent"
)

// prepareComponents 先接入插件 RPC，再加载预装与配置选定的组件。写入在启动回收完成后开放。
func (s *startup) prepareComponents(ctx context.Context) error {
	c := s.core
	bundles, err := bundledDirectory()
	if err != nil {
		return err
	}
	s.writesReady = make(chan struct{})
	grants := &auth.PageGrants{}

	// 1. 三个业务入口共用同一批锁和配置发布队列。
	installer := s.newInstaller(ctx, bundles)
	editor := c.configEditor(installer)
	profileEditor := c.profileEditor(installer, editor, grants)
	c.assembly.bindPluginRPC(installer, editor, profileEditor)

	// 2. 按预装与配置启用的结果重读安装记录，供组件启动使用。
	if !s.options.Embedded {
		if err := c.preinstall(ctx, installer, bundles); err != nil {
			return err
		}
	}
	s.configuredAdapters, err = c.configuredAdapters(ctx, installer, bundles)
	if err != nil {
		return err
	}
	s.installs, err = c.store.Component.Installs(ctx)
	if err != nil {
		return err
	}
	return s.openHTTP(installer, editor, profileEditor)
}

// newInstaller 将目录锁、实例锁及逐组件锁绑定到同一套安装、回滚与生命周期操作。
func (s *startup) newInstaller(ctx context.Context, bundles string) *componentops.Installer {
	c := s.core
	values := c.values
	control := c.assembly.slots
	development := make(map[string]*manifest.Manifest)
	for _, entry := range s.components {
		development[entry.Manifest.ID] = entry.Manifest
	}
	managedSettings := c.settingsWithPublisher(ctx, s.writesReady)
	packageDir := filepath.Join(c.dir, "packages")
	limits := packages.NewLimits(values)
	var catalogLock, instanceLock sync.Mutex
	locks := &concurrent.KeyedLock[string]{}
	gate := &lifecycle.Gate{}
	downloads := github.New(managedSettings, c.httpClient, "", &values, c.stopping, &c.background)
	developmentPages := func(id string) (*manifest.Manifest, fs.FS, map[string][]byte, string) {
		entry, _ := control.Registry.Development(id)
		return entry.Manifest, entry.Binding.Resources.PageRoot, entry.Binding.Resources.I18n, entry.PageRevision
	}
	reader := &catalog.Reader{
		Records: c.store.Component, DevelopmentPages: developmentPages, PackageDir: packageDir,
		Development: development,
	}
	builder := &build.Builder{
		Limits: limits, Tuning: &values, Gate: gate,
		PackageDir: packageDir, Settings: managedSettings, BuildEnvironment: s.environment,
		HTTPClient: downloads.HTTPClient, GitHub: downloads,
	}
	archives := &componentops.Archives{GitHub: downloads, Limits: limits, PackageDir: packageDir}
	inventory := &componentops.Inventory{
		Catalog: reader, Locks: locks, State: control.Registry.State,
		Archives: archives, BundledPackages: bundles,
	}
	lifecycleOps := &componentops.Lifecycle{
		Store:   c.store,
		Catalog: reader, Locks: locks, Gate: gate, CatalogLock: &catalogLock,
		InstanceLock: &instanceLock, Settings: managedSettings, State: control.Registry.State,
		Ready: c.assembly.scheduler.Ready, RemoveRoutes: c.assembly.router.RemoveRouteSnapshot, Adapters: c.assembly.adapters,
		InstanceControl: control.Instances, Process: control, Queue: control.Queue,
	}
	return &componentops.Installer{
		Store:   c.store.Component,
		Catalog: reader, Locks: locks, Gate: gate, CatalogLock: &catalogLock,
		InstanceLock: &instanceLock, Settings: managedSettings, Builder: builder,
		Archives: archives, Inventory: inventory, Lifecycle: lifecycleOps, Changes: control,
	}
}

// configEditor 与安装器共用组件锁，热重载始终读取运行槽的最新登记。
func (c *Core) configEditor(installer *componentops.Installer) *apply.Editor {
	control := c.assembly.slots
	restartDevelopment := func(ctx context.Context, id string) error { return c.RestartDevelopment(ctx, id, nil) }
	return &apply.Editor{
		Store: c.store, PackageDir: installer.Catalog.PackageDir, Locks: installer.Locks,
		Development: installer.Catalog.Development, RestartDevelopment: restartDevelopment, PluginSession: c.assembly.router.PluginSession,
		Gate: installer.Gate, Catalog: installer.Catalog, Projection: control.Registry, CodeConfig: control.Registry.CodeConfig,
		Changes: control, Process: control, Activity: control,
		Queue: control.Queue,
	}
}

// profileEditor 的请求期授权与页面代理共用，取消 Profile 时同时撤销调用和延续。
func (c *Core) profileEditor(installer *componentops.Installer, editor *apply.Editor, grants *auth.PageGrants) *edit.Editor {
	cancelProfile := func(pluginID, profileID string) {
		c.assembly.broker.CancelProfile(pluginID, profileID)
		c.assembly.continuations.CancelProfile(pluginID, profileID)
	}
	return &edit.Editor{
		Store: c.store, Settings: installer.Settings, Locks: installer.Locks,
		CancelAgentProfile: cancelProfile, Router: c.assembly.router, Tools: c.assembly.tools,
		AdminGrants: grants, Config: editor,
		Projection: c.assembly.slots.Registry, Notifications: c.assembly.slots,
	}
}
