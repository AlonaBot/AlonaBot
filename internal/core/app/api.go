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
	"github.com/AlonaBot/AlonaBot/internal/core/agenttask"
	corechangelog "github.com/AlonaBot/AlonaBot/internal/core/changelog"
	corechat "github.com/AlonaBot/AlonaBot/internal/core/chat"
	componentops "github.com/AlonaBot/AlonaBot/internal/core/component"
	adapterconfig "github.com/AlonaBot/AlonaBot/internal/core/component/instances"
	"github.com/AlonaBot/AlonaBot/internal/core/config/apply"
	corediagnostics "github.com/AlonaBot/AlonaBot/internal/core/diagnostics"
	logadmin "github.com/AlonaBot/AlonaBot/internal/core/logging/admin"
	"github.com/AlonaBot/AlonaBot/internal/core/plugindata"
	"github.com/AlonaBot/AlonaBot/internal/core/policy"
	"github.com/AlonaBot/AlonaBot/internal/core/policy/operators"
	coreprefs "github.com/AlonaBot/AlonaBot/internal/core/preferences"
	"github.com/AlonaBot/AlonaBot/internal/core/profile/edit"
	"github.com/AlonaBot/AlonaBot/internal/core/render"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/core/selfupdate"
	"github.com/AlonaBot/AlonaBot/internal/core/tasks"
	"github.com/AlonaBot/AlonaBot/internal/core/telemetry"
	"github.com/AlonaBot/AlonaBot/internal/core/tool/policies"
	coreusage "github.com/AlonaBot/AlonaBot/internal/core/usage"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
)

// httpRoutes 仅为监听端口构建后台路由。插件已通过独立分流器接入相同的业务操作。
func (s *startup) httpRoutes(installer *componentops.Installer, editor *apply.Editor, profileEditor *edit.Editor) *api.Routes {
	c := s.core
	control := c.assembly.slots
	reader, locks, gate := installer.Catalog, installer.Locks, installer.Gate
	builder, managedSettings := installer.Builder, installer.Settings
	downloads, limits, packageDir := builder.GitHub, builder.Limits, reader.PackageDir
	version := Version()
	coreInfo := func() (string, string, time.Time) { return version, c.ListenAddr(), c.startedAt }
	c.telemetry = telemetry.New(telemetry.Options{
		StartedAt: c.startedAt,
		Targets:   c.assembly.slots.Registry.TelemetryTargets,
	})
	pool := &tasks.Pool{Begin: gate.TryBeginWork, Stopping: c.stopping, Running: &c.background}
	sleep := &componentops.Sleep{
		Store: c.store.Component, Gate: gate, Locks: locks,
		Inspect: control.InspectSleep, SuspendIdle: control.Suspend, EnsureActive: control.EnsureActive,
	}
	assets := &componentops.Assets{
		Catalog: reader, CatalogLock: installer.CatalogLock,
		Locks: locks, DevelopmentWebUI: s.webUI,
	}
	instanceEditor := &adapterconfig.Editor{
		Store: c.store, Settings: managedSettings, Adapters: c.assembly.adapters,
		Locks: locks, InstanceLock: installer.InstanceLock, PackageDir: packageDir,
		Components: installer.Lifecycle, Projection: control.Registry, InstanceControl: control.Instances,
	}
	roster := &operators.Roster{
		Policy: c.assembly.policy, AdminLock: new(sync.Mutex), Settings: managedSettings,
	}
	toolPolicies := &policies.Editor{
		Tools: c.assembly.tools, Store: c.store, Locks: locks,
		CatalogLock: installer.CatalogLock, Catalog: reader,
	}
	packageRoutes := &packageapi.HTTPHandler{
		Assets: assets, PackageDir: packageDir,
		Tasks: pool, Settings: managedSettings,
		Gate: gate, Limits: limits,
		Installer: installer, Inventory: installer.Inventory, Lifecycle: installer.Lifecycle, Sleep: sleep, Reload: editor.Reload,
	}
	var liveTrace agenttask.TraceStore
	if c.trace != nil {
		liveTrace = c.trace
	}
	debugRoutes := &debugapihttp.Handler{
		Router: c.assembly.router, Adapters: c.assembly.adapters,
	}
	c.bindDebug(debugRoutes)

	// 登录和页面路由由站点入口单独挂载。
	return &api.Routes{
		Access: &accessapi.Handler{
			Router: c.assembly.router, Locks: locks,
			Policy: c.assembly.policy, Catalog: reader,
			Commands:       &policy.CommandBatch{Policy: c.assembly.policy, Catalog: reader, CatalogLock: installer.CatalogLock, Locks: locks},
			Admins:         roster,
			InstanceAccess: &policy.InstanceAccessEditor{Policy: c.assembly.policy, Catalog: reader, Locks: locks},
		},
		Build: &buildapi.Handler{
			Builder: builder,
		},
		Changelog: &changelog.Handler{
			Service: &corechangelog.Service{Catalog: reader, Locks: locks},
		},
		Chats: &chatapi.Handler{
			Service: &corechat.Service{
				Store: c.store, Options: c.assembly.options,
				Router: c.assembly.router, Catalog: reader,
			},
		},
		Configuration: &configuration.HTTPHandler{
			Locks: locks, Options: c.assembly.options, Settings: managedSettings,
			InstanceLock: installer.InstanceLock, InstanceEditor: instanceEditor,
			Config: editor, Catalog: reader,
			Projection: control.Registry,
		},
		Data: &dataapi.Handler{
			Service: &plugindata.Service{
				Store: c.store, Locks: locks, PackageDir: packageDir,
				Catalog: reader,
			},
		},
		Debug: debugRoutes,
		Diagnostics: &diagnosticapi.Handler{
			Service: &corediagnostics.Service{
				CoreInfo: coreInfo, PackageDir: packageDir, Store: c.store.Component,
				Config: editor, Projection: control.Registry,
			},
		},
		Instances: &instanceapi.Handler{
			Settings: managedSettings, InstanceLock: installer.InstanceLock,
			Locks: locks, InstanceEditor: instanceEditor, Projection: control.Registry,
		},
		Jobs: &jobapi.Handler{
			Scheduler: c.assembly.scheduler, Locks: locks, Catalog: reader,
		},
		Live: &liveapi.Handler{
			Service: &agenttask.Service{
				Store: c.store.Component, Router: c.assembly.router, Tools: c.assembly.tools,
				Trace: liveTrace, Settings: managedSettings,
			},
		},
		Logs: &logapi.Handler{
			Admin: &logadmin.Service{
				Settings: managedSettings, Levels: c.output.Levels(), PackageDir: packageDir,
				Development: reader.Development, Store: c.store.Component, Notifications: control,
			},
			Records: c.output, Stopping: c.stopping,
			Trace: c.trace, TraceEnabled: c.traceEnabled,
			Options: c.assembly.options, Tuning: builder.Tuning,
		},
		Packages: packageRoutes,
		Preferences: &preferences.Handler{
			Render: &render.Service{Settings: managedSettings, HTTPClient: downloads.HTTPClient},
			Service: &coreprefs.Service{
				Settings: managedSettings, Store: c.store.Component,
				Admins: roster, GitHub: downloads,
			},
		},
		Profiles: &profileapi.HTTPHandler{
			CommandsChanged: c.assembly.router.CommandsChanged, Locks: locks, CatalogLock: installer.CatalogLock,
			InstanceLock: installer.InstanceLock, ProfilesEditor: profileEditor,
			ToolPolicies: toolPolicies, Projection: control.Registry,
		},
		System: &systemapi.Handler{
			Host: c, CoreInfo: coreInfo, Gate: gate,
			Telemetry: c.telemetry,
			Storage:   newCoreStorage(c, builder, gate),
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
			Service: &coreusage.Service{Store: c.store},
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
