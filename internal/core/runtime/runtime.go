// Package runtime 拥有 Core 中每个组件的运行槽和串行操作队列。
//
// 启动期由装配方独占写入。Loop 接手后，管理操作、空闲停止、唤醒和退出裁决共用同一所有者，
// 进程树和 Session 的底层停止仍分别由 supervisor 和 host 负责。
package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"

	"github.com/AlonaBot/AlonaBot/contracts/configschema"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/adapter"
	"github.com/AlonaBot/AlonaBot/internal/core/broker"
	"github.com/AlonaBot/AlonaBot/internal/core/host"
	"github.com/AlonaBot/AlonaBot/internal/core/httpproxy"
	"github.com/AlonaBot/AlonaBot/internal/core/idle"
	"github.com/AlonaBot/AlonaBot/internal/core/logging"
	"github.com/AlonaBot/AlonaBot/internal/core/media"
	"github.com/AlonaBot/AlonaBot/internal/core/message"
	"github.com/AlonaBot/AlonaBot/internal/core/process"
	"github.com/AlonaBot/AlonaBot/internal/core/pubsub"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/core/scheduler"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/core/supervisor"
	"github.com/AlonaBot/AlonaBot/internal/inproc"
	"github.com/AlonaBot/AlonaBot/internal/tune"
	"github.com/AlonaBot/AlonaBot/internal/wire"
)

const (
	launchRandomBytes = 32
	emptyConfig       = "{}"
	defaultLocale     = "en-US"
)

// Options 绑定本次 Core 的业务服务及组件启动参数。
type Options struct {
	Harness           *inproc.Harness // 本次同进程测试的组件资源和实例许可。
	Store             *state.Store
	Settings          *settings.File
	Directory         string
	Values            tune.Values
	Output            *logging.Output
	Environment       map[string]string
	Stdio             bool
	RuntimeAdapters   map[string]settings.AdapterSettings
	PluginConfigs     map[string]json.RawMessage // 代码配置覆盖，保留在内存中。
	Lifetime          context.Context
	Stopping          <-chan struct{} // 装配方在关闭管理接纳时关闭。
	Router            *router.Router
	Mux               *router.Mux
	Adapters          *adapter.Registry
	Broker            *broker.Broker
	Media             *media.Store
	Messages          *message.Service
	PubSub            *pubsub.Bus
	Scheduler         *scheduler.Scheduler
	Global            *wire.Budget
	BootstrapProfiles func(context.Context, string, *configschema.Schema, *pb.Bootstrap) error
	CountWake         func(string, string)
}

// Runtime 持有每个组件当前的一份资源所有权及管理操作队列。
type Runtime struct {
	harness           *inproc.Harness
	store             *state.Store
	settings          *settings.File
	dir               string
	values            tune.Values
	output            *logging.Output
	environment       map[string]string
	stdio             bool
	runtimeAdapters   map[string]settings.AdapterSettings
	pluginConfigs     map[string]json.RawMessage
	lifetime          context.Context
	stopping          <-chan struct{}
	router            *router.Router
	mux               *router.Mux
	adapters          *adapter.Registry
	broker            *broker.Broker
	media             *media.Store
	messages          *message.Service
	pubsub            *pubsub.Bus
	scheduler         *scheduler.Scheduler
	global            *wire.Budget
	http              *httpproxy.Server
	bootstrapProfiles func(context.Context, string, *configschema.Schema, *pb.Bootstrap) error

	operations       chan operation
	exits            chan componentExit
	monitors         sync.WaitGroup
	restart          *host.RestartPolicy
	slots            sync.Map // ID → *runningComponent；槽内只有发布的投影对队列外可见。
	development      sync.Map // ID → Development；写入由启动调用者和队列负责。
	schemas          sync.Map // ID → 当前已绑定代次的声明；停止后仍可读。
	codeSnapshots    sync.Map // ID → 经过 SDK 准备的内存配置；休眠后仍供路由使用。
	failures         sync.Map // ID → 已交回运行槽的 Degraded 诊断。
	wakeSessions     sync.Map // router.Caller → *wire.Session；只登记受 Waker 跟踪的 Session。
	stoppedInstances map[[2]string]bool
	waker            *supervisor.Waker
	idle             *idle.Controller
}

// New 建立未启动的 runtime；装配方完成初始启动后交给 Loop。
func New(opt Options) *Runtime {
	c := &Runtime{
		harness: opt.Harness,
		store:   opt.Store, settings: opt.Settings, dir: opt.Directory, values: opt.Values, output: opt.Output,
		environment: opt.Environment, stdio: opt.Stdio, runtimeAdapters: opt.RuntimeAdapters, pluginConfigs: opt.PluginConfigs,
		lifetime: opt.Lifetime, stopping: opt.Stopping, router: opt.Router, mux: opt.Mux, adapters: opt.Adapters,
		broker: opt.Broker, media: opt.Media, messages: opt.Messages, pubsub: opt.PubSub, scheduler: opt.Scheduler,
		global: opt.Global, bootstrapProfiles: opt.BootstrapProfiles, restart: host.NewRestartPolicy(opt.Values),
		operations: make(chan operation), exits: make(chan componentExit), stoppedInstances: make(map[[2]string]bool),
		idle: idle.New(opt.Values),
	}
	c.waker = supervisor.NewWaker(supervisor.WakeOptions{Store: opt.Store.Component, Global: opt.Global,
		QueueRequests: opt.Values.WakeQueueRequests, QueueBytes: opt.Values.WakeQueueBytes, Start: c.startWake, Count: opt.CountWake})
	return c
}

// SetHTTP 在启动组件之前安装 HTTP 分发表。
func (c *Runtime) SetHTTP(proxy *httpproxy.Server) { c.http = proxy }

// SetDevelopment 保存已经核对的开发描述，供本次启动与后续恢复复用。
func (c *Runtime) SetDevelopment(entry Development) { c.development.Store(entry.Manifest.ID, entry) }

// Development 返回组件最近一次交给 runtime 的只读开发描述。
func (c *Runtime) Development(id string) (Development, bool) {
	value, ok := c.development.Load(id)
	if !ok {
		return Development{}, false
	}
	return value.(Development), true
}

// current 返回当前操作拥有的槽；读取方在运行队列或启动期内。
func (c *Runtime) current(id string) *runningComponent {
	value, _ := c.slots.Load(id)
	running, _ := value.(*runningComponent)
	return running
}

// startGate 检查现有槽的所有权，保留无法清理的原因。
func (c *Runtime) startGate(id string) error {
	if running := c.current(id); running != nil {
		if running.cleanupErr != nil {
			return fmt.Errorf("component %s still owns runtime resources: %w", id, running.cleanupErr)
		}
		return fmt.Errorf("component %s already owns a runtime slot", id)
	}
	return nil
}

// reserve 登记本次取得的资源；调用方已通过门禁或由 Journal 确认旧槽交回。
func (c *Runtime) reserve(r *runningComponent) {
	c.failures.Delete(r.id)
	c.publish(r)
	c.slots.Store(r.id, r)
}

// acquireProcess 让 Supervisor 在取得监听或进程资源时登记当前候选。
func (c *Runtime) acquireProcess(r *runningComponent) func(*supervisor.Prepared) {
	return func(prepared *supervisor.Prepared) {
		r.prepared = prepared
		if c.current(r.id) == r {
			c.publish(r)
			return
		}
		c.reserve(r)
	}
}

// LaunchNative 启动给定 Native 描述并发布 Session 绑定，资源仍归 runtime。
func (c *Runtime) LaunchNative(ctx context.Context, in component.Install, spec supervisor.Spec, configuration, instance *configschema.Schema) (router.Caller, *process.Process, error) {
	if err := c.startGate(in.PluginID); err != nil {
		return router.Caller{}, nil, err
	}
	schemas := componentOptionSchemas{config: configuration, adapter: instance}
	r := &runningComponent{id: in.PluginID, install: in, caller: router.NewCaller(in.PluginID, spec.GenerationID), schemas: schemas}
	spec.Handler = c.handler(r, in)
	spec.ObserveRejected = c.rejectionObserver(r)
	if err := c.launch(ctx, r, spec); err != nil {
		return r.caller, nil, err
	}
	return r.caller, r.process.Process, c.attach(ctx, r)
}

// launch 启动 Native 实例，返回时本次资源已移交或可由原准备句柄继续清理。
func (c *Runtime) launch(ctx context.Context, r *runningComponent, spec supervisor.Spec) error {
	spec.Acquired = c.acquireProcess(r)
	spec.Detach = func() { c.detach(r) }
	running, err := supervisor.Launch(ctx, c.store.Component, spec)
	if err != nil {
		r.completeAttachment(err)
	}
	if running != nil {
		c.handoff(r, running)
	} else {
		c.settlePreparation(r)
	}
	return err
}

// handoff 将已经从 Supervisor 交接的 Session 发布到原运行槽。
func (c *Runtime) handoff(r *runningComponent, running *supervisor.Running) {
	r.prepared = nil
	r.process, r.instance = running, running.Instance
	c.publish(r)
}

// settlePreparation 根据准备操作的结果归还槽或保留资源门禁。
func (c *Runtime) settlePreparation(r *runningComponent) {
	if r.prepared == nil {
		return
	}
	if r.prepared.Pending() {
		r.cleanupErr = r.prepared.CleanupError()
		c.publish(r)
	} else {
		c.release(r)
	}
}

// release 归还已清空的运行槽，并保留提交后诊断。
func (c *Runtime) release(r *runningComponent) {
	r.released = true
	if c.slots.CompareAndDelete(r.id, r) && r.failure != nil {
		c.failures.Store(r.id, r.failure)
	}
}

// Start 按开发描述或 Active 恢复指定组件；由当前运行操作直接调用。
func (c *Runtime) Start(ctx context.Context, id string) error {
	if c.State(id) == host.StateActivated.String() {
		return nil
	}
	if err := c.Stop(id, pb.StopReason_STOP_REASON_RESTART); err != nil {
		return err
	}
	if entry, exists := c.Development(id); exists {
		return c.StartDevelopment(ctx, entry)
	}
	in, err := c.store.Component.GetInstall(ctx, id)
	if err != nil {
		return err
	}
	if started, err := c.startReinstalled(ctx, in); started || err != nil {
		return err
	}
	return c.Restore(ctx, in, false)
}

// Restore 恢复安装组件；已提交失败按调用入口保留诊断或停止，候选交接结果保持权威。
func (c *Runtime) Restore(ctx context.Context, in component.Install, retainFailure bool) error {
	running, err := c.startInstalled(ctx, in)
	if err == nil || running == nil || running.committed || running.failure != nil {
		return err
	}
	if retainFailure {
		return errors.Join(err, c.degrade(running, err))
	}
	return errors.Join(err, c.Stop(in.PluginID, pb.StopReason_STOP_REASON_DISABLE))
}

// Restart 停止旧开发实例，资源归还后发布并启动已核对的新描述。
func (c *Runtime) Restart(ctx context.Context, entry Development) error {
	if err := checkDevelopmentProtocol(entry); err != nil {
		return err
	}
	if err := c.Stop(entry.Manifest.ID, pb.StopReason_STOP_REASON_RESTART); err != nil {
		return err
	}
	c.SetDevelopment(entry)
	return c.Start(ctx, entry.Manifest.ID)
}

// Enable 复核运行门禁并恢复 Journal，随后启动原提交代次或已登记的开发描述。
func (c *Runtime) Enable(ctx context.Context, id string) error {
	return c.Do(ctx, func(ctx context.Context) error { return c.enable(ctx, id) })
}

// enable 在运行队列内恢复并启动组件，供启用和重启共用。
func (c *Runtime) enable(ctx context.Context, id string) error {
	if running := c.current(id); running != nil && running.cleanupErr != nil {
		if err := c.Stop(id, pb.StopReason_STOP_REASON_RESTART); err != nil {
			return err
		}
	}
	blocked, err := c.RecoverJournal(ctx)
	if err != nil {
		return err
	}
	if slices.Contains(blocked, id) {
		return fmt.Errorf("plugin %s: old process may still be running", id)
	}
	c.restart.Reset(id)
	return c.Start(ctx, id)
}

// RestartManaged 在当前操作内归还旧槽，再按已提交代次或开发描述重启。
func (c *Runtime) RestartManaged(ctx context.Context, id string) error {
	return c.Do(ctx, func(ctx context.Context) error {
		if err := c.Stop(id, pb.StopReason_STOP_REASON_RESTART); err != nil {
			return err
		}
		return c.enable(ctx, id)
	})
}
