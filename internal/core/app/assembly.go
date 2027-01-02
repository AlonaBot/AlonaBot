package app

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"time"

	"github.com/AlonaBot/AlonaBot/contracts/configschema"
	"github.com/AlonaBot/AlonaBot/contracts/execution"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/api/configuration"
	packageapi "github.com/AlonaBot/AlonaBot/internal/api/packages"
	profileapi "github.com/AlonaBot/AlonaBot/internal/api/profiles"
	coreadapter "github.com/AlonaBot/AlonaBot/internal/core/adapter"
	"github.com/AlonaBot/AlonaBot/internal/core/adapter/remote"
	"github.com/AlonaBot/AlonaBot/internal/core/broker"
	"github.com/AlonaBot/AlonaBot/internal/core/buttons"
	componentops "github.com/AlonaBot/AlonaBot/internal/core/component"
	"github.com/AlonaBot/AlonaBot/internal/core/component/launch"
	"github.com/AlonaBot/AlonaBot/internal/core/component/session"
	"github.com/AlonaBot/AlonaBot/internal/core/component/slots"
	"github.com/AlonaBot/AlonaBot/internal/core/config/apply"
	"github.com/AlonaBot/AlonaBot/internal/core/continuation"
	"github.com/AlonaBot/AlonaBot/internal/core/conversation"
	"github.com/AlonaBot/AlonaBot/internal/core/hook"
	"github.com/AlonaBot/AlonaBot/internal/core/media"
	"github.com/AlonaBot/AlonaBot/internal/core/message"
	"github.com/AlonaBot/AlonaBot/internal/core/metrics"
	coreoptions "github.com/AlonaBot/AlonaBot/internal/core/options"
	"github.com/AlonaBot/AlonaBot/internal/core/policy"
	"github.com/AlonaBot/AlonaBot/internal/core/profile"
	"github.com/AlonaBot/AlonaBot/internal/core/profile/edit"
	"github.com/AlonaBot/AlonaBot/internal/core/pubsub"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/core/scheduler"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/core/tool"
	"github.com/AlonaBot/AlonaBot/internal/core/tracing"
	"github.com/AlonaBot/AlonaBot/internal/shared/clock"
	"github.com/AlonaBot/AlonaBot/internal/shared/inproc"
	"github.com/AlonaBot/AlonaBot/internal/shared/tune"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
)

// assembleCore 装配 Core 的业务服务，登记开发描述并发布本次运行设置。
func (s *startup) assembleCore(ctx context.Context) error {
	c, o := s.core, s.options

	// 1. 完成内部装配后交给 Core，后续阶段失败时由 Core 停止这些服务。
	lifetime := ctx
	if o.Embedded {
		lifetime, c.cancelRuntime = context.WithCancel(context.WithoutCancel(ctx))
	}
	assembled, err := s.assemble(lifetime)
	// 运行槽已建好时，即使回复库打开失败，也由 shutdown 排空运行资源。
	c.assembly = assembled
	if err != nil {
		return err
	}

	// 2. 发布恢复和首次服务请求所需的开发描述、入口及权限。
	for _, entry := range s.components {
		assembled.slots.Registry.SetDevelopment(entry)
	}
	assembled.broker.Register(assembled.mux)
	assembled.media.AddURLService(assembled.mux, s.baseURL)
	var runtimeAdmins []policy.Admin
	for _, admin := range o.RuntimeAdmins {
		runtimeAdmins = append(runtimeAdmins, policy.Admin{AdapterID: admin.AdapterID, UserID: admin.UserID})
	}
	assembled.policy.SetRuntimeAdmins(runtimeAdmins)
	c.applySettings(s.configuration)
	return nil
}

// assembly 保存供运行和停机共用的 Core 服务。
type assembly struct {
	harness *inproc.Harness
	slots   *slots.Controller
	dir     string

	adapters  *coreadapter.Registry
	router    *router.Router
	mux       *router.Mux
	media     *media.Store
	buttons   *buttons.Service
	pubsub    *pubsub.Bus
	broker    *broker.Broker
	messages  *message.Service
	hooks     *hook.Runner
	scheduler *scheduler.Scheduler
	global    *wire.Budget
	metrics   *metrics.Counters
	store     *state.Store
	policy    *policy.Policy
	// continuations 由消息路由装配创建，服务 Broker 共用它登记服务延续。
	continuations *continuation.Registry

	options  *coreoptions.Service
	tools    *tool.Catalog
	settings *settings.File
	trace    tracing.Recorder
}

// assemble 装配 Core 运行服务与固定路由。返回非空装配结果时，调用方负责停机清理。
func (s *startup) assemble(lifetime context.Context) (*assembly, error) {
	store, file, values, dir := s.core.store, s.file, s.values, s.dir

	// 1. 创建共享资源。组件控制器在最后一步装配，回调执行时再读取它。
	a := &assembly{
		trace: tracing.Recorder{Store: s.core.trace, Output: s.core.output}, harness: s.options.Harness,
		dir: dir, store: store, settings: file,
		adapters: coreadapter.NewRegistry(), mux: router.NewMux(),
		global: wire.NewBudget(values.CoreMaxPayload), metrics: &metrics.Counters{},
	}
	a.mux.Trace(a.trace)
	acquireActivity := func(caller router.Caller) (func(), error) {
		return a.slots.AcquireActivity(caller)
	}
	ensureActive := func(ctx context.Context, id string, bytes int64) (func(), error) {
		return a.slots.EnsureActive(ctx, id, bytes)
	}
	if err := a.assembleShared(values, acquireActivity); err != nil {
		return nil, err
	}

	// 2. 路由与消息先共用一套配置文件读取和时钟，再把这些入口交给公开服务。
	var runtimeClock clock.Clock = clock.Real{}
	if harness := a.harness; harness != nil && harness.Now != nil {
		runtimeClock = harnessClock{harness}
	}
	profiles := profile.Reader{Store: store, Settings: file, SchemaAt: func(ctx context.Context, id, active string) (*configschema.Schema, error) {
		return a.slots.Registry.ProfileSchema(ctx, id, active)
	}, CodeConfig: func(id string) json.RawMessage {
		return a.slots.Registry.CodeConfig(id)
	}}
	a.assembleMessageRoutes(values, runtimeClock, profiles, acquireActivity, ensureActive)
	a.assembleServices(values, profiles, acquireActivity, ensureActive)

	// 3. 动态选项复用 Broker，调度器沿用业务路由和唤醒入口。
	a.assembleOptions(values)
	a.assembleScheduler(values, runtimeClock, ensureActive)

	// 4. 用装配好的服务创建运行队列，再接入回复记录。
	s.assembleSlots(lifetime, a, profiles)
	return a, a.messages.Replies.Open(filepath.Join(dir, "runtime"), profiles.ReplySettings)
}

// assembleShared 打开媒体存储，并准备路由依赖的初始权限、默认实例和按钮服务。
func (a *assembly) assembleShared(values tune.Values, acquireActivity func(router.Caller) (func(), error)) error {
	// 媒体操作持有活动引用，阻止读写中的会话休眠。
	var err error
	a.media, err = media.Open(filepath.Join(a.dir, "media"), media.NewLimits(values), time.Now)
	if err != nil {
		return err
	}
	a.media.SetActivity(acquireActivity)

	// 先加载权限和默认实例，再允许 Router 使用这些初始设置。
	p := policy.New(a.store)
	a.policy = p

	var admins []policy.Admin
	for _, admin := range a.settings.Settings().Admins {
		admins = append(admins, policy.Admin{AdapterID: admin.AdapterID, UserID: admin.UserID})
	}
	p.SetAdmins(admins)
	a.adapters.SetDefaults(a.settings.Settings().DefaultInstances())
	if err := p.LoadCommandNames(context.Background()); err != nil {
		return fmt.Errorf("load command names: %w", err)
	}

	// 按钮解析在收到请求时读 Router，不在装配时访问还未创建的 Router。
	a.buttons = buttons.New(a.store.Button, time.Now, values.ButtonTokenTTL, func(id string) (string, []*pb.RouteDescriptor, bool) {
		if generation, routes, ok := a.router.RouteSnapshot(id); ok {
			return generation, routes, true
		}
		plugin, ok := a.router.Plugin(id)
		if !ok || !plugin.Activated() {
			return "", nil, false
		}
		caller, ok := a.router.Caller(id)
		return caller.GenerationID, plugin.Routes(), ok
	})
	return nil
}

// assembleMessageRoutes 绑定事件、Hook、消息和媒体入口；事件进入时才读取互相引用的服务。
func (a *assembly) assembleMessageRoutes(v tune.Values, runtimeClock clock.Clock, profiles profile.Reader,
	acquireActivity func(router.Caller) (func(), error), ensureActive func(context.Context, string, int64) (func(), error),
) {
	// 1. Router 先接入延续和准入，延续回调在实际调用时读取 Router。
	a.continuations = continuation.New(continuation.Options{
		Clock: runtimeClock, Max: v.ContinuationMax, Timeout: v.ContinuationTimeout,
		Prepare: a.media.PrepareIncoming, AcquireActivity: acquireActivity,
		Caller: func(id string) (router.Caller, bool) { return a.router.Caller(id) },
		Call: func(ctx context.Context, inv *router.Invocation, parent uint64, deadline time.Time) (wire.Response, error) {
			// 停用可能发生在原 Handler 获准之后、延续登记之前。
			if failure := a.router.CheckAgentAccess(ctx, inv.PluginID, inv.DefaultTarget); failure != nil {
				return wire.Response{Err: failure}, nil
			}
			if inv.ServiceContinuation != nil {
				return inv.ServiceContinuation(ctx, parent, deadline)
			}
			return a.router.CallContinuation(ctx, inv, parent, deadline)
		},
	})

	a.router = router.New(router.Options{
		MessageContent: a.settings.LogMessageContent, Trace: a.trace, Agent: a.store.Component.AgentID, Dispatched: a.dispatchObserver(),
		Profiles: profiles, EnsureActive: ensureActive, RequestTimeout: v.RequestTimeout,
		Concurrency: v.DispatchConcurrency, QueueEvents: v.DispatchQueueEvents, QueueBytes: v.DispatchQueueBytes,
		Global: a.global, Adapters: a.adapters, Prepare: a.media.PrepareIncoming,
		Buttons: a.buttons.Resolve, Intercept: func(ctx context.Context, ev *pb.Event) bool {
			return a.buttons.InterceptConfirm(ctx, ev) || a.tools.InterceptReply(ctx, ev)
		},
		Policy: a.policy, CommandState: a.policy.CommandState, CommandNames: a.policy.CommandNames,
		Continuations: a.continuations, Metrics: a.metrics, MenuStore: a.store, PluginMetadata: a.commandMetadata,
		SendReply: router.BindReplySender(a.mux.Call),
		PreEvent: func(ctx context.Context, ev *pb.Event) (*pb.EventPayload, bool, error) {
			return a.hooks.PreEvent(ctx, ev)
		},
	})
	a.router.RegisterCommandList(a.mux)

	// 2. 完成 Router 回调的目标，随后由消息服务拥有出站与回复观察。
	hooks := hook.New(a.router, hook.Options{
		Prepare: a.media.PrepareIncoming, Restore: a.media.RestoreIncoming,
		AfterSendConcurrency: v.AfterSendConcurrency, AfterSendCapacity: v.AfterSendCapacity,
		RequestTimeout: v.RequestTimeout, AcquireActivity: acquireActivity,
	})
	a.hooks = hooks
	messages := message.New(a.adapters, a.router, a.policy, a.media.LeaseForSend, a.buttons.Issue, v.RequestTimeout, hooks)
	messages.SetIncomingChain(a.media.PrepareIncomingChain)
	messages.SetCheckSource(a.media.PrepareSendSource)
	a.messages = messages
	a.policy.SetCommandsChanged(a.router.CommandsChanged)

	// 3. 统一登记消息、延续和媒体 RPC，之后才会有组件调用。
	a.continuations.Register(a.mux)
	a.mux.HandleResult(wire.ServiceSend, messages.Send)
	a.mux.HandleResult(wire.ServiceEdit, messages.Edit)
	a.mux.HandleResult(wire.ServiceDelete, messages.Delete)
	a.mux.Handle(wire.ServiceAction, messages.Action)
	// 查询动作和发起调用都走消息服务。
	// 服务先检查谁在请求、请求发往哪里，再读取当前 Adapter 的注册声明。
	a.mux.Handle(wire.ServiceAdapterDiscover, messages.Discover)
	a.mux.Handle(wire.ServiceReadNodes, messages.ReadNodes)
	a.mux.Handle(wire.ServiceDescribeMessage, messages.DescribeMessage)

	a.media.AddServices(a.mux)
	a.media.AddReadServices(a.mux, a.adapters, a.router, a.store.Component.AdapterInstanceAllowed)
}

// assembleServices 登记会话、渲染设置、工具和事件总线的固定 RPC，并让工具调用和其余请求共享 Broker。
func (a *assembly) assembleServices(v tune.Values, profiles profile.Reader,
	acquireActivity func(router.Caller) (func(), error), ensureActive func(context.Context, string, int64) (func(), error),
) {
	// 1. 登记只有 Core 能提供的固定服务。
	conversation.New(a.store.Conversation).Register(a.mux)
	reports := &executionRPC{store: a.store, current: a.router.Caller, capture: a.settings.ExecutionCapture, trace: a.trace.Store}
	a.mux.Handle(execution.Service, reports.recordExecution)
	a.mux.Handle(execution.UsageService, reports.queryUsage)
	a.mux.Handle(wire.ServiceRenderSettings, a.renderSettings)
	a.tools = tool.New(a.store, a.router, profiles, a.store.Component.AgentID)
	a.tools.Register(a.mux)

	// 管理目录的 Adapter 动作声明来自当前活动的组件。
	// 发现时筛掉不可见动作；真正执行前仍要重新读取策略。
	a.tools.SetAdapterDescriptors(func(id string) *pb.AdapterDescriptor { return a.slots.Registry.Descriptor(id) })
	a.messages.SetAdapterActionPolicy(a.tools.AdapterActionPolicies, a.tools.AuthorizeAdapterAction)
	a.pubsub = pubsub.New(pubsub.Options{QueueEvents: v.BusQueueEvents, QueueBytes: v.BusQueueBytes, Metrics: a.metrics, AcquireActivity: acquireActivity})
	a.pubsub.Register(a.mux)

	// 2. 让工具调用与请求转发共用 Broker 的调用链。
	a.broker = broker.New(broker.Options{
		Router: a.router, RequestTimeout: v.RequestTimeout, MaxDepth: v.CallChainMaxDepth,
		Metrics: a.metrics, Agent: a.store.Component.AgentID, EnsureActive: ensureActive,
		Continuations: a.continuations,
	})
	a.tools.RegisterInvoke(a.mux, tool.InvokeOptions{
		Dispatch: a.broker.DispatchTool, EnsureActive: ensureActive,
		Adapters: a.adapters, Buttons: a.buttons, CheckSessionAccess: a.policy.CheckSessionAccess,
		ConfirmTimeout: v.ToolConfirmTimeout, DefaultLocale: func() string { return a.settings.Settings().DefaultLocale },
	})
	a.mux.Forward(a.broker.Call)
}

// renderSettings 将当前渲染设置交给已通过业务门禁的真实组件 Session。
func (a *assembly) renderSettings(_ context.Context, caller router.Caller, in *wire.Inbound) wire.Response {
	if caller.SessionKey == "" || caller.PluginID == router.DebugCallerID {
		return wire.Response{Err: &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_PERMISSION_DENIED, SafeMessage: "render settings require a component session"}}
	}
	if in.Payload.SchemaID != "" {
		return wire.Response{Err: &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, SafeMessage: "render settings request takes no payload"}}
	}

	enabled, endpoint, token := a.settings.RenderSettings()
	if !enabled {
		// 停用时保留磁盘设置，组件无需取得地址和凭据。
		endpoint, token = "", ""
	}
	return wire.Response{Payload: wire.RenderSettingsPayload(enabled, endpoint, token)}
}

// assembleOptions 在每次查询时读取当前组件的 Schema 和已配置的实例。
func (a *assembly) assembleOptions(v tune.Values) {
	a.options = coreoptions.New(coreoptions.Options{
		Schema: func(id string, target coreoptions.SchemaTarget) (*configschema.Schema, bool) {
			return a.slots.Registry.OptionSchema(id, target)
		},
		Router: a.router, Broker: a.broker, Chats: a.store.Chat.List, Page: v.OptionsPage,
		Agent: a.store.Component.AgentID, Instances: a.optionInstances,
	})
}

// assembleScheduler 构造调度器并登记固定服务，将手动触发入口交给本次同进程套件。
func (a *assembly) assembleScheduler(v tune.Values, runtimeClock clock.Clock, ensureActive func(context.Context, string, int64) (func(), error)) {
	var onRun func(string, string, bool)
	if harness := a.harness; harness != nil {
		onRun = harness.Scheduled
	}
	a.scheduler = scheduler.New(scheduler.Options{
		Trace: a.trace, OnRun: onRun, Clock: runtimeClock, Store: a.store,
		JobTimeout: v.JobTimeout, TasksPerPlugin: v.TasksPerPlugin,
		TaskPayloadBytes: v.TaskPayloadBytes, TaskConcurrency: v.TaskConcurrency,
		EnsureActive: ensureActive,
	})
	a.scheduler.Services(a.mux, a.router)

	if harness := a.harness; harness != nil {
		a.bindHarnessScheduler(harness)
	}
}

// assembleSlots 在固定服务和调度器就绪后创建组件运行队列。
func (s *startup) assembleSlots(lifetime context.Context, a *assembly, profiles profile.Reader) {
	output := s.core.output
	registry := slots.NewRegistry(a.store, a.dir, s.options.PluginConfigs)
	instances := slots.NewInstances(a.adapters, s.options.RuntimeAdapters)
	bindings := &slots.Bindings{
		Shared: a.mux.For, Rejected: a.mux.RecordRejected, Adapter: a.bindAdapter,
		ReleaseCalls: a.broker.Release, ReleaseReplies: a.messages.Replies.Release,
		Media: a.media, Router: a.router, PubSub: a.pubsub, Scheduler: a.scheduler,
	}
	launchOptions := slots.Startup{
		Harness: s.options.Harness, Environment: s.environment, Stdio: s.options.Stdio,
		Global: a.global, Profiles: profiles, Levels: output.Levels(),
		ProcessOutput: output.Plugin, InProcessOutput: output.Component,
	}
	countWake := func(id, reason string) { a.metrics.Add(id, metrics.Operation("wake"), metrics.Reason(reason)) }
	a.slots = slots.New(lifetime, s.core.stopping, registry, instances, bindings, launchOptions, a.settings, s.values, countWake)
}

// bindPluginRPC 在组件启动前注册固定服务。插件和 HTTP 入口使用同一组编辑器和写锁。
func (a *assembly) bindPluginRPC(installer *componentops.Installer, profiles *edit.Editor) {
	(&configuration.RPCHandler{
		PatchOwn: func(ctx context.Context, caller router.Caller, baseRevision uint64, profileID string, patch []byte) (apply.Result, error) {
			return profiles.PatchOwnConfig(ctx, installer.CatalogLock, installer.InstanceLock, caller, baseRevision, profileID, patch)
		},
	}).Register(a.mux)
	(&packageapi.RPCHandler{
		Installer: installer, Inventory: installer.Inventory, Policy: a.policy, Profiles: profiles,
	}).Register(a.mux)
	(&profileapi.RPCHandler{
		Editor: profiles, CatalogLock: installer.CatalogLock, InstanceLock: installer.InstanceLock,
		Policy: a.policy, AgentID: a.router.AgentID, CommandsChanged: a.router.CommandsChanged,
	}).Register(a.mux)
}

// bindAdapter 每次只向新建的私有分发表登记当前 Adapter 的入口。
func (a *assembly) bindAdapter(install component.Install, caller router.Caller, fixture bool) (*remote.Process, wire.Handler) {
	process := remote.New(remote.Options{
		AdapterID: install.AdapterID, PluginID: install.PluginID, Store: a.store.Chat,
		Registry: a.adapters, Sink: a.router, Menus: a.router,
		RegisterIncoming: a.media.RegisterIncoming, FixtureCapabilities: fixture,
	})
	local := a.mux.NewPrivate()
	for _, name := range session.AdapterServices() {
		local.Handle(name, process.Handle)
	}
	return process, local.For(caller)
}

// optionInstances 列出已由当前安装组件拥有的配置实例。
func (a *assembly) optionInstances(ctx context.Context) ([]coreoptions.AdapterInstance, error) {
	installed, err := a.store.Component.Installs(ctx)
	if err != nil {
		return nil, err
	}
	owners := make(map[string]string)
	for _, in := range installed {
		if in.Role == component.RoleAdapter && !in.Uninstalled {
			owners[in.AdapterID] = in.PluginID
		}
	}
	var instances []coreoptions.AdapterInstance
	for adapterID, configured := range a.settings.Settings().Adapters {
		owner := owners[adapterID]
		if owner == "" || configured.Package != "" && configured.Package != owner {
			continue
		}
		for instanceID := range configured.Instances {
			instances = append(instances, coreoptions.AdapterInstance{InstanceID: instanceID, AdapterID: adapterID})
		}
	}
	return instances, nil
}

// commandMetadata 返回当前开发描述或已安装清单的名称和简介。
func (a *assembly) commandMetadata(ctx context.Context, id string) (string, string, error) {
	if entry, ok := a.slots.Registry.Development(id); ok {
		return entry.Manifest.Name, entry.Manifest.Description, nil
	}
	in, err := a.store.Component.GetInstall(ctx, id)
	if err != nil {
		return "", "", err
	}
	dir, err := launch.InstalledDirectory(a.dir, in)
	if err != nil {
		return "", "", err
	}
	parsed, err := launch.InstalledManifest(in, dir)
	if err != nil {
		return "", "", err
	}
	return parsed.Manifest.Name, parsed.Manifest.Description, nil
}
