package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"github.com/AlonaBot/AlonaBot/contracts/configschema"
	"github.com/AlonaBot/AlonaBot/contracts/execution"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	coreadapter "github.com/AlonaBot/AlonaBot/internal/core/adapter"
	"github.com/AlonaBot/AlonaBot/internal/core/adapter/remote"
	"github.com/AlonaBot/AlonaBot/internal/core/broker"
	"github.com/AlonaBot/AlonaBot/internal/core/buttons"
	"github.com/AlonaBot/AlonaBot/internal/core/component/launch"
	"github.com/AlonaBot/AlonaBot/internal/core/component/slots"
	"github.com/AlonaBot/AlonaBot/internal/core/continuation"
	"github.com/AlonaBot/AlonaBot/internal/core/conversation"
	"github.com/AlonaBot/AlonaBot/internal/core/hook"
	"github.com/AlonaBot/AlonaBot/internal/core/httpproxy"
	"github.com/AlonaBot/AlonaBot/internal/core/logging"
	"github.com/AlonaBot/AlonaBot/internal/core/media"
	"github.com/AlonaBot/AlonaBot/internal/core/message"
	"github.com/AlonaBot/AlonaBot/internal/core/metrics"
	coreoptions "github.com/AlonaBot/AlonaBot/internal/core/options"
	"github.com/AlonaBot/AlonaBot/internal/core/policy"
	"github.com/AlonaBot/AlonaBot/internal/core/profile"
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
	"google.golang.org/protobuf/proto"
)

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
	http      *httpproxy.Server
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

// assemble 装配 Core 运行服务与固定路由，消息配置按适用的配置文件读取。
func assemble(store *state.Store, trace *tracing.Store, dir string, values tune.Values, file *settings.File, inputs componentInputs) (*assembly, error) {
	// 1. 创建共享资源。组件控制器在最后一步装配，回调执行时再读取它。
	a := &assembly{
		trace: tracing.Recorder{Store: trace, Output: inputs.Output}, harness: inputs.Harness,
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
	a.assembleSlots(values, inputs, profiles)
	if err := a.messages.Replies.Open(filepath.Join(dir, "runtime"), profiles.ReplySettings); err != nil {
		return nil, err
	}
	return a, nil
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
		}})

	a.router = router.New(router.Options{MessageContent: a.settings.LogMessageContent, Trace: a.trace, Agent: a.store.Component.AgentID, Dispatched: a.dispatchObserver(), Profiles: profiles, EnsureActive: ensureActive, RequestTimeout: v.RequestTimeout, Concurrency: v.DispatchConcurrency, QueueEvents: v.DispatchQueueEvents, QueueBytes: v.DispatchQueueBytes,
		Global: a.global, Adapters: a.adapters, Prepare: a.media.PrepareIncoming, Buttons: a.buttons.Resolve, Intercept: a.buttons.InterceptConfirm, Policy: a.policy, CommandState: a.policy.CommandState, CommandNames: a.policy.CommandNames,
		Continuations: a.continuations, Metrics: a.metrics, MenuStore: a.store, PluginMetadata: a.commandMetadata,
		SendReply: router.BindReplySender(a.mux.Call),
		PreEvent: func(ctx context.Context, ev *pb.Event) (*pb.EventPayload, bool, error) {
			return a.hooks.PreEvent(ctx, ev)
		}})
	a.router.RegisterCommandList(a.mux)

	// 2. 完成 Router 回调的目标，随后由消息服务拥有出站与回复观察。
	hooks := hook.New(a.router, hook.Options{Prepare: a.media.PrepareIncoming, Restore: a.media.RestoreIncoming, AfterSendConcurrency: v.AfterSendConcurrency, AfterSendCapacity: v.AfterSendCapacity, RequestTimeout: v.RequestTimeout, AcquireActivity: acquireActivity})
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
	a.mux.Handle(execution.Service, a.recordExecution)
	a.mux.Handle(execution.UsageService, a.queryUsage)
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
	a.broker = broker.New(broker.Options{Router: a.router, RequestTimeout: v.RequestTimeout, MaxDepth: v.CallChainMaxDepth, Metrics: a.metrics, Agent: a.store.Component.AgentID, EnsureActive: ensureActive, Continuations: a.continuations})
	a.tools.RegisterInvoke(a.mux, tool.InvokeOptions{Dispatch: a.broker.DispatchTool, EnsureActive: ensureActive, Adapters: a.adapters, Buttons: a.buttons, CheckSessionAccess: a.policy.CheckSessionAccess,
		ConfirmTimeout: v.ToolConfirmTimeout, DefaultLocale: func() string { return a.settings.Settings().DefaultLocale }})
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

// componentInputs 保存 Core 启动时选定的开发组件与进程资源。
type componentInputs struct {
	Harness         *inproc.Harness
	Output          *logging.Output
	Environment     map[string]string
	Stdio           bool
	RuntimeAdapters map[string]settings.AdapterSettings
	PluginConfigs   map[string]json.RawMessage
	Lifetime        context.Context
	Stopping        <-chan struct{}
}

// assembleSlots 在固定服务和调度器就绪后创建组件运行队列。
func (a *assembly) assembleSlots(v tune.Values, inputs componentInputs, profiles profile.Reader) {
	registry := slots.NewRegistry(a.store, a.dir, inputs.PluginConfigs)
	instances := slots.NewInstances(a.adapters, inputs.RuntimeAdapters)
	bindings := &slots.Bindings{Shared: a.mux.For, Rejected: a.mux.RecordRejected, Adapter: a.bindAdapter, ReleaseCalls: a.broker.Release, ReleaseReplies: a.messages.Replies.Release, Media: a.media, Router: a.router, PubSub: a.pubsub, Scheduler: a.scheduler}
	startup := slots.Startup{Harness: inputs.Harness, Environment: inputs.Environment, Stdio: inputs.Stdio, Global: a.global, Profiles: profiles, Levels: inputs.Output.Levels(), ProcessOutput: inputs.Output.Plugin, InProcessOutput: inputs.Output.Component}
	countWake := func(id, reason string) { a.metrics.Add(id, metrics.Operation("wake"), metrics.Reason(reason)) }
	a.slots = slots.New(inputs.Lifetime, inputs.Stopping, registry, instances, bindings, startup, a.settings, v, countWake)
}

// bindAdapter 每次只向新建的私有分发表登记当前 Adapter 的入口。
func (a *assembly) bindAdapter(install component.Install, caller router.Caller, fixture bool) (*remote.Process, wire.Handler) {
	process := remote.New(remote.Options{AdapterID: install.AdapterID, PluginID: install.PluginID, Store: a.store.Chat, Registry: a.adapters, Sink: a.router, RegisterIncoming: a.media.RegisterIncoming, FixtureCapabilities: fixture})
	local := a.mux.NewPrivate()
	process.Services(local)
	return process, local.For(caller)
}

// dispatchObserver 将分发结果交给本次同进程套件；没有观察者时返回 nil。
func (a *assembly) dispatchObserver() func(router.Dispatch) {
	if harness := a.harness; harness != nil && harness.Dispatched != nil {
		return func(d router.Dispatch) {
			result := inproc.Dispatch{Started: d.Started, TraceIDs: d.TraceIDs, InstanceID: d.InstanceID, SourceEventID: d.SourceEventID, Waiting: d.Waiting}
			for _, outcome := range d.Outcomes {
				result.Outcomes = append(result.Outcomes, inproc.Outcome{TraceID: outcome.TraceID, PluginID: outcome.PluginID, RouteID: outcome.RouteID, ErrorCode: int32(outcome.Err.GetCode()), SafeMessage: outcome.Err.GetSafeMessage(), Waiting: outcome.Waiting})
			}
			for _, diagnostic := range d.Diagnostics {
				result.Diagnostics = append(result.Diagnostics, inproc.Diagnostic{Phase: string(diagnostic.Phase), TraceID: diagnostic.TraceID, PluginID: diagnostic.PluginID, RouteID: diagnostic.RouteID, ErrorCode: int32(diagnostic.Err.GetCode()), SafeMessage: diagnostic.Err.GetSafeMessage()})
			}
			harness.Dispatched(result)
		}
	}
	return nil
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

// validateComponents 核对开发描述之间及其与现有安装的身份，拒绝重复或冲突的组件声明。
func validateComponents(components []launch.Development, installs []component.Install) error {
	ids := make(map[string]bool)
	adapters := make(map[string]bool)
	agent := false
	for _, entry := range components {
		m := entry.Manifest
		if ids[m.ID] {
			return fmt.Errorf("duplicate component ID %s", m.ID)
		}
		ids[m.ID] = true

		if m.Role == component.RoleAgent {
			if agent {
				return fmt.Errorf("duplicate agent component %s", m.ID)
			}
			agent = true
		}

		if m.AdapterID != "" {
			if adapters[m.AdapterID] {
				return fmt.Errorf("duplicate adapter_id %s", m.AdapterID)
			}
			adapters[m.AdapterID] = true
		}

		// 开发组件只能替换同角色、同平台的开发安装，不能占用正式安装或其他实例的身份。
		for _, installed := range installs {
			if installed.Uninstalled {
				continue
			}
			if installed.PluginID == m.ID {
				if installed.Source != component.DevelopmentSource || installed.Role != m.Role || installed.AdapterID != m.AdapterID {
					return fmt.Errorf("component %s conflicts with installed component", m.ID)
				}
			} else if m.AdapterID != "" && installed.AdapterID == m.AdapterID {
				return fmt.Errorf("adapter_id %s conflicts with installed component %s", m.AdapterID, installed.PluginID)
			} else if m.Role == component.RoleAgent && installed.Role == component.RoleAgent {
				return fmt.Errorf("agent conflicts with installed component %s", installed.PluginID)
			}
		}
	}

	return nil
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

// bindHarnessScheduler 将手动触发入口交给同进程套件，并把调度回包转换成分发结果。
func (a *assembly) bindHarnessScheduler(harness *inproc.Harness) {
	completed := func(pluginID, routeID string, notify func(inproc.Dispatch)) func(string, wire.Response, error) {
		return func(runID string, response wire.Response, err error) {
			failure := response.Err
			if err != nil {
				var callError *wire.CallError
				if errors.As(err, &callError) {
					failure = callError.ErrorInfo
				} else {
					failure = &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_INTERNAL, SafeMessage: err.Error()}
				}
			} else if failure == nil {
				outcome := &pb.HandlerOutcome{}
				if response.Payload.Encoding != pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF || response.Payload.SchemaID != validate.SchemaID(outcome) || response.Payload.SchemaVersion != 1 {
					failure = &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_INTERNAL, SafeMessage: "invalid scheduled HandlerOutcome schema"}
				} else if err := proto.Unmarshal(response.Payload.Bytes, outcome); err != nil {
					failure = &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_INTERNAL, SafeMessage: err.Error()}
				}
			}
			notify(inproc.Dispatch{RunID: runID, Outcomes: []inproc.Outcome{{PluginID: pluginID, RouteID: routeID, ErrorCode: int32(failure.GetCode()), SafeMessage: failure.GetSafeMessage()}}})
		}
	}
	harness.Trigger = func(ctx context.Context, pluginID, jobID string, notify func(inproc.Dispatch)) error {
		return a.scheduler.Trigger(ctx, pluginID, jobID, completed(pluginID, "job."+jobID, notify))
	}
	harness.TriggerTask = func(ctx context.Context, pluginID, taskName, key string, notify func(inproc.Dispatch)) error {
		return a.scheduler.TriggerTask(ctx, pluginID, taskName, key, completed(pluginID, "task."+taskName, notify))
	}
}

type harnessClock struct{ h *inproc.Harness }

// Now 读取同进程测试套件的当前时间。
func (c harnessClock) Now() time.Time { return c.h.Now() }

// AfterFunc 沿同一套件时钟登记到期回调。
func (c harnessClock) AfterFunc(d time.Duration, f func()) clock.Timer { return c.h.AfterFunc(d, f) }

// NewTimer 沿同一套件时钟登记到期通知。
func (c harnessClock) NewTimer(d time.Duration) clock.Timer { return c.h.NewTimer(d) }
