package app

import (
	"context"
	"crypto/sha512"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"time"

	"github.com/AlonaBot/AlonaBot/contracts/configschema"
	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/clock"
	"github.com/AlonaBot/AlonaBot/internal/componentresources"
	coreadapter "github.com/AlonaBot/AlonaBot/internal/core/adapter"
	"github.com/AlonaBot/AlonaBot/internal/core/broker"
	"github.com/AlonaBot/AlonaBot/internal/core/buttons"
	"github.com/AlonaBot/AlonaBot/internal/core/continuation"
	"github.com/AlonaBot/AlonaBot/internal/core/conversation"
	"github.com/AlonaBot/AlonaBot/internal/core/hook"
	"github.com/AlonaBot/AlonaBot/internal/core/httpproxy"
	"github.com/AlonaBot/AlonaBot/internal/core/media"
	"github.com/AlonaBot/AlonaBot/internal/core/message"
	"github.com/AlonaBot/AlonaBot/internal/core/metrics"
	coreoptions "github.com/AlonaBot/AlonaBot/internal/core/options"
	"github.com/AlonaBot/AlonaBot/internal/core/policy"
	"github.com/AlonaBot/AlonaBot/internal/core/pubsub"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/core/runtime"
	"github.com/AlonaBot/AlonaBot/internal/core/scheduler"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
	"github.com/AlonaBot/AlonaBot/internal/core/tool"
	"github.com/AlonaBot/AlonaBot/internal/inproc"
	"github.com/AlonaBot/AlonaBot/internal/tune"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"github.com/AlonaBot/AlonaBot/sdk"
	"github.com/AlonaBot/AlonaBot/sdk/adapter"
	"google.golang.org/protobuf/proto"
)

const (
	devSource   = "dev"
	emptyConfig = "{}"
)

// Component 保留开发组件的角色与装配资源，由对应的构造函数生成。
type Component struct {
	root    *sdk.Plugin
	adapter interface {
		Owner() any
		AdapterID() string
	}
	adapterSession  func() any
	role            state.Role
	manifest        *manifest.Manifest
	binding         componentresources.Binding
	explicitBinding bool
	executable      string
	packageDir      string // 独立开发进程的工程目录。
	packageManifest []byte
	digest          []byte
	stdio           bool
}

// PluginComponent 登记由生成资源确定身份的开发插件或唯一 Agent。
func PluginComponent(root *sdk.Plugin) Component {
	return Component{root: root, role: state.RolePlugin}
}

// AdapterComponent 登记由生成资源确定身份的开发 Adapter。
func AdapterComponent[I adapter.Instance](a adapter.Adapter[I]) Component {
	binding := adapter.Bind(a)
	return Component{
		adapter: binding, adapterSession: func() any { return binding.NewSession() },
		role: state.RoleAdapter,
	}
}

// WithResources 为组件装配显式指定构建资源；空入口沿用组件自身的入口。
func (c Component) WithResources(binding componentresources.Binding) Component {
	c.binding, c.explicitBinding = binding, true
	return c
}

// ExecutableComponent 复制包 manifest，启动时按 manifest 确定开发组件的角色。
func ExecutableComponent(path string, packageManifest []byte, packageDir string) Component {
	return Component{executable: path, packageManifest: append([]byte(nil), packageManifest...), packageDir: packageDir}
}

// launchDescription 将开发对象和本次构建资源装配成 runtime 的启动描述。
func (entry Component) launchDescription() runtime.Development {
	description := runtime.Development{Manifest: entry.manifest, Binding: entry.binding,
		Executable: entry.executable, PackageDir: entry.packageDir, Digest: entry.digest, Stdio: entry.stdio}
	if entry.executable == "" {
		description.RunInProcess = func(launch *inproc.Launch) error {
			if entry.role == state.RoleAdapter {
				return inproc.Adapter.Run(entry.adapterSession(), launch)
			}
			return inproc.Plugin(entry.root, launch)
		}
	}
	return description
}

// validateComponents 核对开发组件的资源、角色与安装身份，拒绝重复或冲突的组件声明。
func validateComponents(components []Component, installs []state.Install) error {
	ids := make(map[string]bool)
	adapters := make(map[string]bool)
	agent := false
	for i := range components {
		entry := &components[i]
		var generated componentresources.Resources
		var m *manifest.Manifest
		var warnings []string
		if entry.executable != "" {
			parsed, err := manifest.Parse(entry.packageManifest)
			if err != nil {
				return err
			}
			m = parsed.Manifest
			warnings = parsed.Warnings
			if m.Role == state.RoleWebUI && m.Entrypoint == "" {
				return fmt.Errorf("component %s has no executable role", m.ID)
			}
			entry.role, entry.manifest = m.Role, m
			if err := entry.loadExecutableResources(); err != nil {
				return err
			}
			generated = entry.binding.Resources
		} else {
			var object any = entry.root
			if entry.role == state.RoleAdapter {
				object = entry.adapter.Owner()
			}
			if object == nil || (reflect.ValueOf(object).Kind() == reflect.Pointer && reflect.ValueOf(object).IsNil()) {
				return fmt.Errorf("component %T is nil", object)
			}
			var pkgPath string
			if entry.role == state.RoleAdapter {
				pkgPath = inproc.AdapterEntry(object)
			} else {
				pkgPath = inproc.PluginEntry(object)
			}

			binding := entry.binding
			if !entry.explicitBinding {
				var found bool
				binding, found = componentresources.Lookup(pkgPath)
				if !found {
					return fmt.Errorf("entry package %q has no registered resources; use alonabot build or alonabot run", pkgPath)
				}
			}
			if binding.Entry == "" {
				binding.Entry = pkgPath
			}
			entry.binding = binding
			generated = binding.Resources
			if len(generated.Manifest) == 0 {
				return fmt.Errorf("component %T has no project manifest", object)
			}

			parsed, err := manifest.ParseProject(generated.Manifest)
			if err != nil {
				return fmt.Errorf("component %T: %w", object, err)
			}
			m = parsed.Manifest
			warnings = parsed.Warnings
		}
		if entry.role == state.RolePlugin && m.Role == state.RoleAgent {
			entry.role = state.RoleAgent
		}
		for _, warning := range warnings {
			slog.Warn(fmt.Sprintf("Component %s has a project manifest warning: %s", m.ID, warning), "plugin_id", m.ID, "warning", warning)
		}
		if m.Role != entry.role {
			return fmt.Errorf("component %s has role %s, expected %s", m.ID, m.Role, entry.role)
		}
		if ids[m.ID] {
			return fmt.Errorf("duplicate component ID %s", m.ID)
		}
		ids[m.ID] = true
		if entry.role == state.RoleAgent {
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
			_, problems := configschema.Parse(generated.AdapterConfigSchema)
			if len(problems) != 0 {
				return fmt.Errorf("adapter %s instance schema: %v", m.ID, problems)
			}
		}
		for _, installed := range installs {
			if installed.Uninstalled {
				continue
			}
			if installed.PluginID == m.ID {
				if installed.Source != devSource || installed.Role != entry.role || installed.AdapterID != m.AdapterID {
					return fmt.Errorf("component %s conflicts with installed component", m.ID)
				}
			} else if m.AdapterID != "" && installed.AdapterID == m.AdapterID {
				return fmt.Errorf("adapter_id %s conflicts with installed component %s", m.AdapterID, installed.PluginID)
			} else if entry.role == state.RoleAgent && installed.Role == state.RoleAgent {
				return fmt.Errorf("agent conflicts with installed component %s", installed.PluginID)
			}
		}
		entry.manifest = m
	}
	return nil
}

type assembly struct {
	runtime *runtime.Runtime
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

	options  *coreoptions.Service
	tools    *tool.Catalog
	settings *settings.File
}

// assembleWithMessageConfig 装配 Core 运行服务与固定路由；messageConfig 为 nil 时按适用的 Profile 读取消息配置，装配失败时返回错误。
func assembleWithMessageConfig(store *state.Store, dir string, v tune.Values, file *settings.File, messageConfig func(context.Context, string, *pb.Event) (json.RawMessage, error), runtimeOptions runtime.Options) (*assembly, error) {
	a := &assembly{dir: dir, store: store, settings: file, adapters: coreadapter.NewRegistry(), mux: router.NewMux(), global: wire.NewBudget(v.CoreMaxPayload), metrics: &metrics.Counters{}}
	var err error
	a.media, err = media.Open(filepath.Join(dir, "media"), media.NewLimits(v), time.Now)
	if err != nil {
		return nil, err
	}
	a.media.SetActivity(a.acquireActivity)
	if messageConfig == nil {
		messageConfig = a.profileMessageConfig
	}
	p := policy.New(store)
	a.policy = p
	var admins []policy.Admin
	for _, admin := range a.settings.Settings().Admins {
		admins = append(admins, policy.Admin{AdapterID: admin.AdapterID, UserID: admin.UserID})
	}
	p.SetAdmins(admins)
	a.adapters.SetDefaults(a.settings.Settings().DefaultInstances())
	if err := p.LoadCommandNames(context.Background()); err != nil {
		return nil, fmt.Errorf("load command names: %w", err)
	}
	a.buttons = buttons.New(store, time.Now, v.ButtonTokenTTL, func(id string) (string, []*pb.RouteDescriptor, bool) {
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
	// Router、Hook Runner 与消息服务互相引用：Router 先建，Send 与 PreEvent 在调用时才读取之后赋值的变量。
	var messages *message.Service
	var hooks *hook.Runner
	// 延续调用的 Manager 先于 Router 创建，回调在调用时才读取 a.router。
	var runtimeClock clock.Clock = clock.Real{}
	if harness := inproc.HarnessFor(dir); harness != nil && harness.Now != nil {
		runtimeClock = harnessClock{harness}
	}
	continuations := continuation.New(continuation.Options{Clock: runtimeClock, Max: v.ContinuationMax, Timeout: v.ContinuationTimeout, Prepare: a.media.PrepareIncoming, AcquireActivity: a.acquireActivity,
		Caller: func(id string) (router.Caller, bool) { return a.router.Caller(id) },
		Call: func(ctx context.Context, inv *router.Invocation, parent uint64, deadline time.Time) (wire.Response, error) {
			return a.router.CallContinuation(ctx, inv, parent, deadline)
		}})
	var dispatched func(router.Dispatch)
	if harness := inproc.HarnessFor(dir); harness != nil && harness.Dispatched != nil {
		dispatched = func(d router.Dispatch) {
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
	a.router = router.New(router.Options{Agent: a.agentID, Dispatched: dispatched, MessageConfig: messageConfig, Profile: a.resolveProfile, EnsureActive: a.ensureActive, RequestTimeout: v.RequestTimeout, Concurrency: v.DispatchConcurrency, QueueEvents: v.DispatchQueueEvents, QueueBytes: v.DispatchQueueBytes,
		Global: a.global, Adapters: a.adapters, Prepare: a.media.PrepareIncoming, Buttons: a.buttons.Resolve, Intercept: a.buttons.InterceptConfirm, Policy: p, CommandState: p.CommandState, Prefixes: a.commandPrefixes, CommandNames: p.CommandNames,
		Continuations: continuations, Metrics: a.metrics, MenuStore: a.store, PluginMetadata: a.commandMetadata,
		Send: func(ctx context.Context, c router.Caller, in *wire.Inbound) wire.Response {
			return messages.Send(ctx, c, in)
		},
		PreEvent: func(ctx context.Context, ev *pb.Event) (*pb.EventPayload, bool, error) {
			return hooks.PreEvent(ctx, ev)
		}})
	a.router.RegisterCommandList(a.mux)
	hooks = hook.New(a.router, hook.Options{Prepare: a.media.PrepareIncoming, Restore: a.media.RestoreIncoming, AfterSendConcurrency: v.AfterSendConcurrency, AfterSendCapacity: v.AfterSendCapacity, RequestTimeout: v.RequestTimeout, AcquireActivity: a.acquireActivity})
	a.hooks = hooks
	messages = message.New(a.adapters, p, a.media.LeaseForSend, a.buttons.Issue, v.RequestTimeout, hooks)
	messages.SetObserver(a.router.ObserveReply)
	messages.SetReply(a.replySettings)
	messages.SetIncomingChain(a.media.PrepareIncomingChain)
	messages.SetCheckSource(a.media.PrepareSendSource)
	a.messages = messages
	p.SetCommandsChanged(a.router.CommandsChanged)
	continuations.Register(a.mux)
	a.mux.Handle(wire.ServiceSend, messages.Send)
	a.mux.Handle(wire.ServiceEdit, messages.Edit)
	a.mux.Handle(wire.ServiceDelete, messages.Delete)
	a.mux.Handle(wire.ServiceAction, messages.Action)
	a.mux.Handle(wire.ServiceReadNodes, messages.ReadNodes)
	a.mux.Handle(wire.ServiceDescribeMessage, messages.DescribeMessage)
	a.mux.Handle(wire.ServiceCheckMessage, messages.CheckMessage)
	a.media.AddServices(a.mux)
	a.media.AddReadServices(a.mux, a.adapters, a.router, store.AdapterInstanceAllowed)
	conversation.New(store).Register(a.mux)
	a.tools = tool.New(store, a.router, a.agentID)
	a.tools.SetProfile(a.toolProfile)
	a.tools.Register(a.mux)
	a.pubsub = pubsub.New(pubsub.Options{QueueEvents: v.BusQueueEvents, QueueBytes: v.BusQueueBytes, Metrics: a.metrics, AcquireActivity: a.acquireActivity})
	a.pubsub.Register(a.mux)
	a.broker = broker.New(broker.Options{Router: a.router, RequestTimeout: v.RequestTimeout, MaxDepth: v.CallChainMaxDepth, Metrics: a.metrics, Agent: a.agentID, EnsureActive: a.ensureActive})
	a.tools.RegisterInvoke(a.mux, tool.InvokeOptions{Dispatch: a.broker.DispatchTool, Adapters: a.adapters, Buttons: a.buttons, CheckSessionAccess: p.CheckSessionAccess,
		ConfirmTimeout: v.ToolConfirmTimeout, DefaultLocale: func() string { return a.settings.Settings().DefaultLocale }})
	a.mux.Forward(a.broker.Call)
	a.options = coreoptions.New(coreoptions.Options{Schema: func(id string, kind coreoptions.SchemaKind) (*configschema.Schema, bool) {
		return a.runtime.OptionSchema(id, kind)
	}, Router: a.router, Broker: a.broker, Chats: store.Chats, Page: v.OptionsPage, Agent: a.agentID, Instances: func(ctx context.Context) ([]coreoptions.AdapterInstance, error) {
		installed, err := store.Installs(ctx)
		if err != nil {
			return nil, err
		}
		owners := make(map[string]string)
		for _, in := range installed {
			if in.Role == state.RoleAdapter && !in.Uninstalled {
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
	}})
	var onRun func(string, string, bool)
	if harness := inproc.HarnessFor(dir); harness != nil {
		onRun = harness.Scheduled
	}
	a.scheduler = scheduler.New(scheduler.Options{OnRun: onRun, Clock: runtimeClock, JobTimeout: v.JobTimeout, Store: store, TasksPerPlugin: v.TasksPerPlugin, TaskPayloadBytes: v.TaskPayloadBytes, TaskConcurrency: v.TaskConcurrency, EnsureActive: a.ensureActive})
	a.scheduler.Services(a.mux, a.router.PluginFor)
	if harness := inproc.HarnessFor(dir); harness != nil {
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
	runtimeOptions.Store, runtimeOptions.Settings = store, file
	runtimeOptions.Directory, runtimeOptions.Values = dir, v
	runtimeOptions.Router, runtimeOptions.Mux, runtimeOptions.Adapters = a.router, a.mux, a.adapters
	runtimeOptions.Broker, runtimeOptions.Media, runtimeOptions.Messages = a.broker, a.media, a.messages
	runtimeOptions.PubSub, runtimeOptions.Scheduler, runtimeOptions.Global = a.pubsub, a.scheduler, a.global
	runtimeOptions.BootstrapProfiles = a.bootstrapProfiles
	runtimeOptions.CountWake = func(id, reason string) { a.metrics.Add(id, metrics.Kind("wake"), metrics.Reason(reason)) }
	a.runtime = runtime.New(runtimeOptions)

	if err := messages.OpenReplyStore(filepath.Join(dir, "runtime")); err != nil {
		return nil, err
	}
	return a, nil
}

// loadExecutableResources 将资源与当前二进制摘要配对；重建改变身份时保留旧 Session。
func (entry *Component) loadExecutableResources() error {
	path, err := filepath.Abs(entry.executable)
	if err != nil {
		return err
	}
	content, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	digest := sha512.Sum512_256(content)
	raw, err := os.ReadFile(fmt.Sprintf("%s.%x.json", path, digest[:]))
	resources := componentresources.Resources{}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err == nil {
		if err := json.Unmarshal(raw, &resources); err != nil {
			return err
		}
		parsed, err := manifest.Parse(resources.Manifest)
		if err != nil {
			return err
		}
		m := parsed.Manifest
		if m.ID != entry.manifest.ID || m.Role != entry.manifest.Role || m.AdapterID != entry.manifest.AdapterID {
			return fmt.Errorf("development component identity changed: %s", entry.manifest.ID)
		}
		entry.manifest = m
	}
	entry.executable, entry.digest, entry.binding.Resources = path, digest[:], resources
	return nil
}

type harnessClock struct{ h *inproc.Harness }

// Now 读取同进程测试套件的当前时间。
func (c harnessClock) Now() time.Time { return c.h.Now() }

// AfterFunc 沿同一套件时钟登记到期回调。
func (c harnessClock) AfterFunc(d time.Duration, f func()) clock.Timer { return c.h.AfterFunc(d, f) }

// NewTimer 沿同一套件时钟登记到期通知。
func (c harnessClock) NewTimer(d time.Duration) clock.Timer { return c.h.NewTimer(d) }
