package app

import (
	"context"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	"github.com/AlonaBot/AlonaBot/internal/api"
	accessapi "github.com/AlonaBot/AlonaBot/internal/api/access"
	buildapi "github.com/AlonaBot/AlonaBot/internal/api/build"
	"github.com/AlonaBot/AlonaBot/internal/api/changelog"
	chatapi "github.com/AlonaBot/AlonaBot/internal/api/chats"
	"github.com/AlonaBot/AlonaBot/internal/api/configuration"
	dataapi "github.com/AlonaBot/AlonaBot/internal/api/data"
	debugapihttp "github.com/AlonaBot/AlonaBot/internal/api/debug"
	diagnosticapi "github.com/AlonaBot/AlonaBot/internal/api/diagnostics"
	instanceapi "github.com/AlonaBot/AlonaBot/internal/api/instances"
	jobapi "github.com/AlonaBot/AlonaBot/internal/api/jobs"
	liveapi "github.com/AlonaBot/AlonaBot/internal/api/live"
	logapi "github.com/AlonaBot/AlonaBot/internal/api/logs"
	packageapi "github.com/AlonaBot/AlonaBot/internal/api/packages"
	"github.com/AlonaBot/AlonaBot/internal/api/preferences"
	profileapi "github.com/AlonaBot/AlonaBot/internal/api/profiles"
	systemapi "github.com/AlonaBot/AlonaBot/internal/api/system"
	taskapi "github.com/AlonaBot/AlonaBot/internal/api/tasks"
	toolapi "github.com/AlonaBot/AlonaBot/internal/api/tools"
	usageapi "github.com/AlonaBot/AlonaBot/internal/api/usage"
	"github.com/AlonaBot/AlonaBot/internal/core/adminauth"
	"github.com/AlonaBot/AlonaBot/internal/core/build"
	componentops "github.com/AlonaBot/AlonaBot/internal/core/component"
	"github.com/AlonaBot/AlonaBot/internal/core/component/catalog"
	adapterconfig "github.com/AlonaBot/AlonaBot/internal/core/component/instances"
	"github.com/AlonaBot/AlonaBot/internal/core/component/launch"
	"github.com/AlonaBot/AlonaBot/internal/core/config/apply"
	"github.com/AlonaBot/AlonaBot/internal/core/gc"
	"github.com/AlonaBot/AlonaBot/internal/core/github"
	"github.com/AlonaBot/AlonaBot/internal/core/httpproxy"
	"github.com/AlonaBot/AlonaBot/internal/core/idle"
	"github.com/AlonaBot/AlonaBot/internal/core/lifecycle"
	"github.com/AlonaBot/AlonaBot/internal/core/packages"
	"github.com/AlonaBot/AlonaBot/internal/core/policy/operators"
	"github.com/AlonaBot/AlonaBot/internal/core/profile/edit"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/core/secret"
	"github.com/AlonaBot/AlonaBot/internal/core/selfupdate"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/core/tasks"
	"github.com/AlonaBot/AlonaBot/internal/core/telemetry"
	"github.com/AlonaBot/AlonaBot/internal/core/tool/policies"
	"github.com/AlonaBot/AlonaBot/internal/core/webhost"
	"github.com/AlonaBot/AlonaBot/internal/shared/adminapi"
	"github.com/AlonaBot/AlonaBot/internal/shared/concurrent"
	"github.com/AlonaBot/AlonaBot/internal/shared/tune"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
)

// newManagement 创建管理服务及采样器，在返回前将管理 RPC 登记到固定路由。
func (c *Core) newManagement(ctx context.Context, components []launch.Development, webUI fs.FS, values *tune.Values, managementReady <-chan struct{}, adminGrants *adminauth.PageGrants, environment map[string]string) (*componentops.Installer, string, error) {
	// 1. 固定本次可管理的开发组件和预装来源。包目录定位失败时尚未创建服务。
	development := make(map[string]*manifest.Manifest)
	for _, entry := range components {
		development[entry.Manifest.ID] = entry.Manifest
	}
	version := Version()
	managedSettings := c.managementSettings(ctx, managementReady)
	bundles, err := bundledDirectory()
	if err != nil {
		return nil, "", err
	}

	// 2. 绑定本次 Core 的资源及运行队列，供管理请求和只读采样共用。
	c.telemetry = telemetry.New(telemetry.Options{
		StartedAt: c.startedAt,
		Targets:   c.assembly.slots.Registry.TelemetryTargets,
	})
	packageDir := filepath.Join(c.dir, "packages")
	limits := packages.NewLimits(*values)
	var catalogLock, instanceLock, adminLock sync.Mutex
	locks := &concurrent.KeyedLock[string]{}
	gate := &lifecycle.Gate{}
	pool := &tasks.Pool{Begin: gate.TryBeginWork, Stopping: c.stopping, Running: &c.background}
	downloads := github.New(managedSettings, c.httpClient, "", values, c.stopping, &c.background)
	control := c.assembly.slots
	coreInfo := func() (string, string, time.Time) { return version, c.http.Addr, c.startedAt }
	developmentPages := func(id string) (*manifest.Manifest, fs.FS, map[string][]byte, string) {
		entry, _ := control.Registry.Development(id)
		return entry.Manifest, entry.Binding.Resources.PageRoot, entry.Binding.Resources.I18n, entry.PageRevision
	}
	sleepPolicy := func(ctx context.Context, in component.Install) (adminapi.SleepPolicy, error) {
		return c.managementSleepPolicy(ctx, in, development[in.PluginID])
	}
	cancelProfile := func(pluginID, profileID string) {
		c.assembly.broker.CancelProfile(pluginID, profileID)
		c.assembly.continuations.CancelProfile(pluginID, profileID)
	}
	restartDevelopment := func(ctx context.Context, id string) error { return c.RestartDevelopment(ctx, id, nil) }
	reader := &catalog.Reader{
		Records: c.store.Component, DevelopmentPages: developmentPages, PackageDir: packageDir,
		Development: development,
	}
	builder := &build.Builder{
		Limits: limits, Tuning: values, Gate: gate,
		PackageDir: packageDir, Settings: managedSettings, BuildEnvironment: environment,
		HTTPClient: downloads.HTTPClient, GitHub: downloads,
	}
	editor := &apply.Editor{
		Store: c.store, PackageDir: packageDir, Locks: locks,
		Development: development, RestartDevelopment: restartDevelopment, PluginSession: c.assembly.router.PluginSession,
		Gate: gate, Catalog: reader, Projection: control.Registry, CodeConfig: control.Registry.CodeConfig,
		Changes: control, Process: control, Activity: control,
		Queue: control.Queue,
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
	installer := &componentops.Installer{
		Store:   c.store.Component,
		Catalog: reader, Locks: locks, Gate: gate, CatalogLock: &catalogLock,
		InstanceLock: &instanceLock, Settings: managedSettings, Builder: builder,
		Archives: archives, Inventory: inventory, Lifecycle: lifecycleOps, Changes: control,
	}
	sleep := &componentops.Sleep{
		Store: c.store.Component, Gate: gate, Locks: locks,
		SuspendIdle: control.Suspend, EnsureActive: control.EnsureActive,
	}
	instanceEditor := &adapterconfig.Editor{
		Store: c.store, Settings: managedSettings, Adapters: c.assembly.adapters,
		Locks: locks, InstanceLock: &instanceLock, PackageDir: packageDir,
		Components: lifecycleOps, Projection: control.Registry, InstanceControl: control.Instances,
	}
	profileEditor := &edit.Editor{
		Store: c.store, Settings: managedSettings, Locks: locks,
		CancelAgentProfile: cancelProfile, Router: c.assembly.router, Tools: c.assembly.tools,
		AdminGrants: adminGrants, Config: editor,
		Projection: control.Registry, Notifications: control,
	}
	roster := &operators.Roster{
		Policy: c.assembly.policy, AdminLock: &adminLock, Settings: managedSettings,
	}
	toolPolicies := &policies.Editor{
		Tools: c.assembly.tools, Store: c.store, Locks: locks,
		CatalogLock: &catalogLock, Catalog: reader,
	}
	packageRoutes := &packageapi.Handler{
		Store: c.store, Locks: locks, PackageDir: packageDir,
		Tasks: pool, Policy: c.assembly.policy, Settings: managedSettings,
		SleepPolicy: sleepPolicy, DevelopmentWebUI: webUI, CatalogLock: &catalogLock,
		Gate: gate, Limits: limits, Catalog: reader,
		Installer: installer, Inventory: inventory, Lifecycle: lifecycleOps, Sleep: sleep, Reload: editor.Reload,
	}
	debugRoutes := &debugapihttp.Handler{
		Router: c.assembly.router, Adapters: c.assembly.adapters,
	}
	c.bindManagementDebug(debugRoutes)

	// 3. 将适配器绑定到相同的业务对象，HTTP 和插件调用共享写入顺序。
	routes := &api.Routes{
		Access: &accessapi.Handler{
			Store: c.store, Router: c.assembly.router, Locks: locks,
			Policy: c.assembly.policy, CatalogLock: &catalogLock, Catalog: reader,
			Admins: roster,
		},
		Build: &buildapi.Handler{
			Builder: builder,
		},
		Changelog: &changelog.Handler{
			Store: c.store, Locks: locks, Catalog: reader,
		},
		Chats: &chatapi.Handler{
			Options: c.assembly.options, Store: c.store, Router: c.assembly.router,
			Catalog: reader,
		},
		Configuration: &configuration.Handler{
			Locks: locks, Options: c.assembly.options, Settings: managedSettings,
			Store: c.store, InstanceLock: &instanceLock, InstanceEditor: instanceEditor,
			Config: editor, Catalog: reader,
			Projection: control.Registry,
		},
		Data: &dataapi.Handler{
			Store: c.store, Locks: locks, PackageDir: packageDir,
			Catalog: reader,
		},
		Debug: debugRoutes,
		Diagnostics: &diagnosticapi.Handler{
			CoreInfo: coreInfo, PackageDir: packageDir, Store: c.store,
			Config: editor, Projection: control.Registry,
		},
		Instances: &instanceapi.Handler{
			Store: c.store, Settings: managedSettings, InstanceLock: &instanceLock,
			Locks: locks, InstanceEditor: instanceEditor, Projection: control.Registry,
			InstanceControl: control.Instances,
		},
		Jobs: &jobapi.Handler{
			Scheduler: c.assembly.scheduler, Locks: locks, Catalog: reader,
		},
		Live: &liveapi.Handler{
			Store: c.store, Router: c.assembly.router, Tools: c.assembly.tools,
			Trace: c.trace, Settings: managedSettings,
		},
		Logs: &logapi.Handler{
			Settings: managedSettings, Records: c.output, PackageDir: packageDir,
			Stopping: c.stopping, Levels: c.output.Levels(), Development: development,
			Store: c.store, Trace: c.trace, TraceEnabled: c.traceEnabled,
			Options: c.assembly.options, Tuning: values, Notifications: control,
		},
		Packages: packageRoutes,
		Preferences: &preferences.Handler{
			Settings: managedSettings, Store: c.store, HTTPClient: downloads.HTTPClient,
			Policy: c.assembly.policy, AdminLock: &adminLock, GitHub: downloads,
		},
		Profiles: &profileapi.Handler{
			Router: c.assembly.router, Locks: locks, CatalogLock: &catalogLock,
			InstanceLock: &instanceLock, AdminGrants: adminGrants, Policy: c.assembly.policy,
			Store: c.store, Settings: managedSettings, ProfilesEditor: profileEditor,
			ToolPolicies: toolPolicies, Projection: control.Registry,
		},
		System: &systemapi.Handler{
			Host: c, CoreInfo: coreInfo, Gate: gate,
			Telemetry: c.telemetry,
			Updater: &selfupdate.Updater{
				Running: &c.background, Gate: gate, Limits: limits,
				Catalog: reader, GitHub: downloads, Restart: c.RequestRestart,
			},
		},
		Tasks: &taskapi.Handler{
			Tasks: pool,
		},
		ToolPolicies: &toolapi.Handler{Tools: c.assembly.tools, Policies: toolPolicies},
		Usage: &usageapi.Handler{
			Store: c.store,
		},
	}
	c.management = routes
	routes.Profiles.RegisterProfiles(c.assembly.mux)
	routes.Configuration.RegisterConfigPatch(c.assembly.mux)
	routes.Packages.RegisterPackages(c.assembly.mux)
	return installer, bundles, nil
}

// managementSettings 在启动阶段直接发布设置，管理入口就绪后改由组件队列串行发布并刷新命令。
func (c *Core) managementSettings(ctx context.Context, managementReady <-chan struct{}) *settings.File {
	return c.assembly.settings.WithPublisher(func(change func() error) error {
		publish := func() error {
			err := change()
			c.assembly.router.CommandsChanged()
			return err
		}
		select {
		case <-managementReady:
			return c.assembly.slots.Queue.Do(ctx, func(context.Context) error { return publish() })
		default:
			return publish() // 启动阶段尚无并发管理写入，也没有休眠实例。
		}
	})
}

// bindManagementDebug 将调试请求和会话资源归还接到现有路由及消息服务。
func (c *Core) bindManagementDebug(options *debugapihttp.Handler) {
	options.DebugCall = func(ctx context.Context, caller router.Caller, in *wire.Inbound) wire.Response {
		if in.Target == wire.ServiceAdapterCheckMessage {
			return c.assembly.messages.CheckForDebug(ctx, caller, in)
		}
		return c.assembly.mux.For(caller)(ctx, in)
	}
	options.DebugRelease = func(caller router.Caller) {
		if err := c.assembly.messages.Replies.Release(caller); err != nil {
			slog.Error(fmt.Sprintf("Failed to release reply decorations: %v", err), "error", err)
		}
		c.assembly.media.ReleaseSession(caller.SessionKey)
	}
	options.DebugMedia = c.assembly.media.ReadDebugIncoming
}

// serveHTTP 绑定管理、组件和媒体的共享监听器；监听失败时将错误留给启动流程清理。
func (c *Core) serveHTTP(baseURL *url.URL, listen string, authentication *adminauth.Auth, adminMux *http.ServeMux, managementReady <-chan struct{}) error {
	// 1. 将管理写入与后置回收串行化，保留无需等待该锁的只读和独立操作。
	managementHandler := c.management.Handler(authentication)
	var managementWrites sync.Mutex // 覆盖元数据写入与随后的引用回收。
	administration := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-c.stopping:
			http.Error(w, "Core is stopping", http.StatusServiceUnavailable)
			return
		default:
		}

		if r.Method == http.MethodGet || r.Method == http.MethodHead || r.Method == http.MethodOptions {
			managementHandler.ServeHTTP(w, r)
			return
		}
		select {
		case <-managementReady:
		case <-c.stopping:
			http.Error(w, "Core is stopping", http.StatusServiceUnavailable)
			return
		}
		// 调试调用沿业务链等待平台或 Handler，使用各自生命周期锁；进程生命周期与自更新写端点使用独立非阻塞互斥锁，
		// 不受元数据写锁阻塞且不触发后置资源回收。
		debugCall := r.Method == http.MethodPost && (r.URL.Path == adminapi.Prefix+"/debug/events" || r.URL.Path == adminapi.Prefix+"/debug/adapters/call")
		coreLifecycle := strings.HasPrefix(r.URL.Path, adminapi.Prefix+"/core/lifecycle/")
		coreUpdate := strings.HasPrefix(r.URL.Path, adminapi.Prefix+"/core/update/")
		if debugCall || coreLifecycle || coreUpdate {
			managementHandler.ServeHTTP(w, r)
			return
		}
		managementWrites.Lock()
		defer managementWrites.Unlock()
		managementHandler.ServeHTTP(w, r)
		// 元数据操作也需要回收；统一排入运行循环，避免和候选准备交错。
		if err := c.assembly.slots.Queue.Do(context.WithoutCancel(r.Context()), func(ctx context.Context) error {
			_, err := gc.Collect(ctx, c.store, secret.New(c.store.Component), filepath.Join(c.dir, "packages"))
			return err
		}); err != nil {
			slog.Error(fmt.Sprintf("Failed to collect resources after a management operation: %v", err), "error", err)
		}
	})

	// 2. 绑定管理、开发页面和组件代理，并保留原始请求路径供各入口校验。
	adminMux.Handle(adminapi.Prefix+"/", administration)
	adminMux.Handle("/api/", administration)
	adminMux.Handle("/plugin-pages/", administration)
	adminMux.Handle("/api", administration)
	static := c.management.Packages.WebUI()
	adminMux.Handle("/", static)
	admin := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/"), "/")
		// 让所属入口拒绝原始路径，避免 ServeMux 先清理再重定向到另一份资源。
		if r.URL.Path != "/" && (!fs.ValidPath(name) || strings.ContainsAny(name, "\\:\x00")) {
			if strings.HasPrefix(r.URL.Path, "/api/") {
				administration.ServeHTTP(w, r)
			} else {
				static.ServeHTTP(w, r)
			}
			return
		}
		adminMux.ServeHTTP(w, r)
	})
	publicHost := webhost.New(webhost.Options{BaseURL: baseURL, Proxy: c.assembly.http, Admin: admin, Media: c.assembly.media})

	// 3. 绑定唯一监听器，再交接地址与异步错误通知。
	listener, err := net.Listen("tcp", listen)
	if err != nil {
		return fmt.Errorf("listen HTTP: %w", err)
	}
	if harness := c.assembly.harness; harness != nil {
		harness.DebugURL = "http://" + listener.Addr().String()
		harness.DebugHost = baseURL.Host
	}
	c.http = &http.Server{Addr: listener.Addr().String(), Handler: publicHost, ErrorLog: slog.NewLogLogger(slog.Default().Handler(), slog.LevelError)}
	c.httpErrors = make(chan error, 1)
	go func() { c.httpErrors <- c.http.Serve(listener) }()
	return nil
}

// bindHTTP 接通组件路由与运行槽，供管理端口和嵌入 Handler 共用。
func (c *Core) bindHTTP(baseURL *url.URL, auth *adminauth.Auth, grants *adminauth.PageGrants) {
	proxy := httpproxy.New(auth)
	proxy.AdminGrants, proxy.RequestTimeout = grants, c.values.RequestTimeout
	proxy.SetWake(c.assembly.router.RouteSnapshot, c.assembly.slots.EnsureActive)
	c.assembly.http = proxy
	c.assembly.slots.Bindings.SetHTTP(proxy)
	if c.embedded {
		c.handler = newEmbeddedHTTP(webhost.New(webhost.Options{BaseURL: baseURL, Proxy: proxy, Media: c.assembly.media, PublicOnly: true}), c.values.StopTotal)
	}
}

// managementSleepPolicy 返回组件的自动休眠准入与手动休眠资格。
func (c *Core) managementSleepPolicy(ctx context.Context, in component.Install, development *manifest.Manifest) (adminapi.SleepPolicy, error) {
	m := development
	if m == nil {
		directory, err := launch.InstalledDirectory(c.dir, in)
		if err != nil {
			return adminapi.SleepPolicy{}, err
		}
		parsed, err := launch.InstalledManifest(in, directory)
		if err != nil {
			return adminapi.SleepPolicy{}, err
		}
		m = parsed.Manifest
	}
	sleep := c.assembly.settings.Settings().Sleep
	// 先按声明和设置判定，仅在允许手动休眠时读取路由。
	policy := idle.Resolve(sleep, m, c.assembly.slots.IdleMode(in), nil)
	if policy.Suspension.Eligible {
		resolved, _, err := c.assembly.slots.SleepPolicy(ctx, in, sleep)
		switch {
		case err == nil:
			policy = resolved
		case policy.Reason == idle.ReasonAlwaysOn && resolved.Suspension.Reason == idle.ReasonRouteSnapshotUnavailable:
			policy.Suspension = resolved.Suspension
		default:
			return adminapi.SleepPolicy{}, err
		}
	}
	return adminapi.SleepPolicy{Policy: policy.Policy, EffectivePolicy: policy.EffectivePolicy,
		SleepCapable: policy.SleepCapable, Eligible: policy.Eligible, Reason: policy.Reason, Warnings: policy.Warnings, Suspension: adminapi.Suspension(policy.Suspension)}, nil
}
