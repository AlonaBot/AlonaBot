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
	"github.com/AlonaBot/AlonaBot/internal/adminapi"
	"github.com/AlonaBot/AlonaBot/internal/core/adminauth"
	"github.com/AlonaBot/AlonaBot/internal/core/gc"
	"github.com/AlonaBot/AlonaBot/internal/core/httpproxy"
	"github.com/AlonaBot/AlonaBot/internal/core/idle"
	"github.com/AlonaBot/AlonaBot/internal/core/manage"
	"github.com/AlonaBot/AlonaBot/internal/core/packages"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/core/runtime"
	"github.com/AlonaBot/AlonaBot/internal/core/secret"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/core/telemetry"
	"github.com/AlonaBot/AlonaBot/internal/core/webhost"
	"github.com/AlonaBot/AlonaBot/internal/tune"
	"github.com/AlonaBot/AlonaBot/internal/wire"
)

// newManagement 创建管理服务及采样器，在返回前将管理 RPC 登记到固定路由。
func (c *Core) newManagement(ctx context.Context, components []runtime.Development, webUI fs.FS, values *tune.Values, managementReady <-chan struct{}, adminGrants *adminauth.PageGrants, environment map[string]string) (*manage.Service, string, error) {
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
		Targets:   c.assembly.runtime.TelemetryTargets,
	})
	options := manage.Options{
		AdminGrants:        adminGrants,
		Logs:               c.output,
		Trace:              c.trace,
		TraceEnabled:       c.traceEnabled,
		HTTPClient:         c.httpClient,
		BuildEnvironment:   environment,
		Stopping:           c.stopping,
		Components:         c.assembly.runtime,
		RestartDevelopment: func(ctx context.Context, id string) error { return c.RestartDevelopment(ctx, id, nil) },
		Store:              c.store,
		Settings:           managedSettings,
		Policy:             c.assembly.policy,
		Router:             c.assembly.router,
		CancelAgentProfile: func(pluginID, profileID string) {
			c.assembly.broker.CancelProfile(pluginID, profileID)
			c.assembly.continuations.CancelProfile(pluginID, profileID)
		},
		Options: c.assembly.options,
		Tools:   c.assembly.tools,
		SleepPolicy: func(ctx context.Context, in component.Install) (manage.SleepPolicy, error) {
			return c.managementSleepPolicy(ctx, in, development[in.PluginID])
		},
		CoreInfo:         func() (string, string, time.Time) { return version, c.http.Addr, c.startedAt },
		CoreLifecycle:    c,
		Telemetry:        c.telemetry,
		Adapters:         c.assembly.adapters,
		Scheduler:        c.assembly.scheduler,
		Packages:         filepath.Join(c.dir, "packages"),
		BundledPackages:  bundles,
		Limits:           packages.NewLimits(*values),
		Tuning:           values,
		Development:      development,
		DevelopmentWebUI: webUI,
		DevelopmentPages: func(id string) (*manifest.Manifest, fs.FS, map[string][]byte, string) {
			entry, _ := c.assembly.runtime.Development(id)
			return entry.Manifest, entry.Binding.Resources.PageRoot, entry.Binding.Resources.I18n, entry.PageRevision
		},
	}
	c.bindManagementDebug(&options)

	// 3. 固定服务共用 HTTP 管理面的状态与写入规则。
	management := manage.New(options)
	c.management = management
	management.RegisterProfiles(c.assembly.mux)
	management.RegisterConfigPatch(c.assembly.mux)
	management.RegisterPackages(c.assembly.mux)
	return management, bundles, nil
}

// managementSettings 共享设置快照；启动回收完成后，经 runtime 串行化发布并刷新命令。
func (c *Core) managementSettings(ctx context.Context, managementReady <-chan struct{}) *settings.File {
	return c.assembly.settings.WithPublisher(func(change func() error) error {
		publish := func() error {
			err := change()
			c.assembly.router.CommandsChanged()
			return err
		}
		select {
		case <-managementReady:
			return c.assembly.runtime.Do(ctx, func(context.Context) error { return publish() })
		default:
			return publish() // 启动阶段尚无并发管理写入，也没有休眠实例。
		}
	})
}

// bindManagementDebug 将调试请求和会话资源归还接到现有路由及消息服务。
func (c *Core) bindManagementDebug(options *manage.Options) {
	options.DebugCall = func(ctx context.Context, caller router.Caller, in *wire.Inbound) wire.Response {
		if in.Target == wire.ServiceAdapterCheckMessage {
			return c.assembly.messages.CheckForDebug(ctx, caller, in)
		}
		return c.assembly.mux.For(caller)(ctx, in)
	}
	options.DebugRelease = func(caller router.Caller) {
		if err := c.assembly.messages.Release(caller); err != nil {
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
		if err := c.assembly.runtime.Do(context.WithoutCancel(r.Context()), func(ctx context.Context) error {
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
	static := c.management.WebUI()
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
	proxy.SetWake(c.assembly.router.RouteSnapshot, c.assembly.runtime.EnsureActive)
	c.assembly.http = proxy
	c.assembly.runtime.SetHTTP(proxy)
	if c.embedded {
		c.handler = newEmbeddedHTTP(webhost.New(webhost.Options{BaseURL: baseURL, Proxy: proxy, Media: c.assembly.media, PublicOnly: true}), c.values.StopTotal)
	}
}

// managementSleepPolicy 返回组件的自动休眠准入与手动休眠资格。
func (c *Core) managementSleepPolicy(ctx context.Context, in component.Install, development *manifest.Manifest) (manage.SleepPolicy, error) {
	m := development
	if m == nil {
		directory, err := runtime.InstalledDirectory(c.dir, in)
		if err != nil {
			return manage.SleepPolicy{}, err
		}
		parsed, err := runtime.InstalledManifest(in, directory)
		if err != nil {
			return manage.SleepPolicy{}, err
		}
		m = parsed.Manifest
	}
	sleep := c.assembly.settings.Settings().Sleep
	// 先按声明和设置判定，仅在允许手动休眠时读取路由。
	policy := idle.Resolve(sleep, m, c.assembly.runtime.IdleMode(in), nil)
	if policy.Suspension.Eligible {
		resolved, _, err := c.assembly.runtime.SleepPolicy(ctx, in, sleep)
		switch {
		case err == nil:
			policy = resolved
		case policy.Reason == idle.ReasonAlwaysOn && resolved.Suspension.Reason == idle.ReasonRouteSnapshotUnavailable:
			policy.Suspension = resolved.Suspension
		default:
			return manage.SleepPolicy{}, err
		}
	}
	return manage.SleepPolicy{Policy: policy.Policy, EffectivePolicy: policy.EffectivePolicy,
		SleepCapable: policy.SleepCapable, Eligible: policy.Eligible, Reason: policy.Reason, Warnings: policy.Warnings, Suspension: manage.Suspension(policy.Suspension)}, nil
}
