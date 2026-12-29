package app

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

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
	componentops "github.com/AlonaBot/AlonaBot/internal/core/component"
	adapterconfig "github.com/AlonaBot/AlonaBot/internal/core/component/instances"
	"github.com/AlonaBot/AlonaBot/internal/core/config/apply"
	"github.com/AlonaBot/AlonaBot/internal/core/policy"
	"github.com/AlonaBot/AlonaBot/internal/core/policy/operators"
	"github.com/AlonaBot/AlonaBot/internal/core/profile/edit"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/core/selfupdate"
	"github.com/AlonaBot/AlonaBot/internal/core/tasks"
	"github.com/AlonaBot/AlonaBot/internal/core/telemetry"
	"github.com/AlonaBot/AlonaBot/internal/core/tool/policies"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
)

// httpRoutes 仅为监听端口构建后台路由。插件已通过独立分流器接入相同的业务操作。
func (s *startup) httpRoutes(installer *componentops.Installer, editor *apply.Editor, profileEditor *edit.Editor) *api.Routes {
	c := s.core
	control := c.assembly.slots
	reader, locks, gate := installer.Catalog, installer.Locks, installer.Gate
	builder, managedSettings := installer.Builder, installer.Settings
	downloads, limits, packageDir := builder.GitHub, builder.Limits, reader.PackageDir
	var adminLock sync.Mutex
	version := Version()
	coreInfo := func() (string, string, time.Time) { return version, c.ListenAddr(), c.startedAt }
	c.telemetry = telemetry.New(telemetry.Options{
		StartedAt: c.startedAt,
		Targets:   c.assembly.slots.Registry.TelemetryTargets,
	})
	pool := &tasks.Pool{Begin: gate.TryBeginWork, Stopping: c.stopping, Running: &c.background}
	sleep := &componentops.Sleep{
		Store: c.store.Component, Gate: gate, Locks: locks,
		SuspendIdle: control.Suspend, EnsureActive: control.EnsureActive,
	}
	instanceEditor := &adapterconfig.Editor{
		Store: c.store, Settings: managedSettings, Adapters: c.assembly.adapters,
		Locks: locks, InstanceLock: installer.InstanceLock, PackageDir: packageDir,
		Components: installer.Lifecycle, Projection: control.Registry, InstanceControl: control.Instances,
	}
	roster := &operators.Roster{
		Policy: c.assembly.policy, AdminLock: &adminLock, Settings: managedSettings,
	}
	toolPolicies := &policies.Editor{
		Tools: c.assembly.tools, Store: c.store, Locks: locks,
		CatalogLock: installer.CatalogLock, Catalog: reader,
	}
	packageRoutes := &packageapi.HTTPHandler{
		Store: c.store, Locks: locks, PackageDir: packageDir,
		Tasks: pool, Settings: managedSettings,
		SleepPolicy: control.InspectSleep, DevelopmentWebUI: s.webUI, CatalogLock: installer.CatalogLock,
		Gate: gate, Limits: limits, Catalog: reader,
		Installer: installer, Inventory: installer.Inventory, Lifecycle: installer.Lifecycle, Sleep: sleep, Reload: editor.Reload,
	}
	debugRoutes := &debugapihttp.Handler{
		Router: c.assembly.router, Adapters: c.assembly.adapters,
	}
	c.bindDebug(debugRoutes)

	// 登录和页面路由由站点入口单独挂载。
	return &api.Routes{
		Access: &accessapi.Handler{
			Store: c.store, Router: c.assembly.router, Locks: locks,
			Policy: c.assembly.policy, Catalog: reader,
			Commands: &policy.CommandBatch{Policy: c.assembly.policy, Catalog: reader, CatalogLock: installer.CatalogLock, Locks: locks},
			Admins:   roster,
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
		Configuration: &configuration.HTTPHandler{
			Locks: locks, Options: c.assembly.options, Settings: managedSettings,
			Store: c.store, InstanceLock: installer.InstanceLock, InstanceEditor: instanceEditor,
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
			Store: c.store, Settings: managedSettings, InstanceLock: installer.InstanceLock,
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
			Stopping: c.stopping, Levels: c.output.Levels(), Development: reader.Development,
			Store: c.store, Trace: c.trace, TraceEnabled: c.traceEnabled,
			Options: c.assembly.options, Tuning: builder.Tuning, Notifications: control,
		},
		Packages: packageRoutes,
		Preferences: &preferences.Handler{
			Settings: managedSettings, Store: c.store, HTTPClient: downloads.HTTPClient,
			Policy: c.assembly.policy, AdminLock: &adminLock, GitHub: downloads,
		},
		Profiles: &profileapi.HTTPHandler{
			CommandsChanged: c.assembly.router.CommandsChanged, Locks: locks, CatalogLock: installer.CatalogLock,
			InstanceLock: installer.InstanceLock, ProfilesEditor: profileEditor,
			ToolPolicies: toolPolicies, Projection: control.Registry,
		},
		System: &systemapi.Handler{
			Host: c, CoreInfo: coreInfo, Gate: gate,
			Telemetry: c.telemetry,
			Storage: &coreStorage{
				core: c, builder: builder, gate: gate,
			},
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
}

// bindDebug 将调试请求和会话资源归还接到现有路由及消息服务。
func (c *Core) bindDebug(options *debugapihttp.Handler) {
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
