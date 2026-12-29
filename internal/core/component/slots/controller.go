// Package slots 串行裁决组件的启动、重载、退出与停机，维护每个代次的资源所有权。
//
// 包的组成：
//   - [Controller] 启动、停止、重载和休眠组件；[Controller.Loop] 是执行这些操作的运行队列循环。
//   - [Queue] 接纳操作，[Queue.Do] 等待操作执行完；[Registry] 提供运行槽的只读视图。
//   - [Bindings] 把组件 Session 接到 Router、Bus、HTTP、调度等业务入口，[Instances] 管理 Adapter 实例。
//   - [Controller.EnsureActive] 唤醒组件，[Controller.Suspend] 手动休眠，[Controller.ApplySleep] 应用新的休眠设置。
//
// 休眠与唤醒的完整流程见 docs/agent/architecture/runtime/hibernation.md。
package slots

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"

	"github.com/AlonaBot/AlonaBot/contracts/configschema"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/adapter"
	"github.com/AlonaBot/AlonaBot/internal/core/adapter/remote"
	"github.com/AlonaBot/AlonaBot/internal/core/component/launch"
	"github.com/AlonaBot/AlonaBot/internal/core/host"
	"github.com/AlonaBot/AlonaBot/internal/core/httpproxy"
	"github.com/AlonaBot/AlonaBot/internal/core/idle"
	"github.com/AlonaBot/AlonaBot/internal/core/logging"
	"github.com/AlonaBot/AlonaBot/internal/core/media"
	"github.com/AlonaBot/AlonaBot/internal/core/packages"
	"github.com/AlonaBot/AlonaBot/internal/core/process"
	"github.com/AlonaBot/AlonaBot/internal/core/profile"
	"github.com/AlonaBot/AlonaBot/internal/core/pubsub"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/core/scheduler"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/core/supervisor"
	"github.com/AlonaBot/AlonaBot/internal/shared/inproc"
	"github.com/AlonaBot/AlonaBot/internal/shared/tune"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
)

const launchRandomBytes = 32

// Registry 仅发布运行槽的只读视图和当前代次的声明。槽的修改权属于启动方或运行队列。
type Registry struct {
	store         *state.Store
	dir           string
	pluginConfigs map[string]json.RawMessage
	slots         sync.Map
	development   sync.Map
	schemas       sync.Map
	codeConfigs   sync.Map
	failures      sync.Map
}

// Instances 在运行队列中管理 Adapter 实例，记录由用户显式停止的实例。
type Instances struct {
	registry         *Registry
	queue            *Queue
	adapters         *adapter.Registry
	settings         *settings.File
	runtimeAdapters  map[string]settings.AdapterSettings
	stoppedInstances map[[2]string]bool
}

// Queue 是组件操作的运行队列，操作由 [Controller.Loop] 逐个执行。
type Queue struct {
	operations chan operation
	stopping   <-chan struct{}
	applySleep func(context.Context) error
}

// Bindings 将组件 Session 挂接到本次 Core 的业务入口，解绑时按原身份释放资源。
type Bindings struct {
	Shared         func(router.Caller) wire.Handler
	Rejected       func(context.Context, router.Caller, *wire.Inbound, string, pb.ErrorCode)
	Adapter        func(component.Install, router.Caller, bool) (*remote.Process, wire.Handler)
	ReleaseCalls   func(router.Caller)
	ReleaseReplies func(router.Caller) error
	Media          *media.Store
	Router         *router.Router
	PubSub         *pubsub.Bus
	Scheduler      *scheduler.Scheduler
	registry       *Registry
	waker          *supervisor.Waker
	wakeSessions   sync.Map
	http           *httpproxy.Server
}

// Startup 指定进程和同进程组件共用的启动资源。
type Startup struct {
	Harness         *inproc.Harness
	Environment     map[string]string
	Stdio           bool
	Global          *wire.Budget
	Profiles        profile.Reader
	Levels          *logging.Levels
	ProcessOutput   func(string, string, ...slog.Attr) *logging.Source
	InProcessOutput func(string, string, ...slog.Attr) slog.Handler
}

// Controller 拥有唯一的退出裁决循环，启动期结束后由 Loop 接管。
type Controller struct {
	Registry  *Registry
	Instances *Instances
	Queue     *Queue
	Bindings  *Bindings
	startup   Startup
	settings  *settings.File
	values    tune.Values
	lifetime  context.Context
	exits     chan componentExit
	monitors  sync.WaitGroup
	restart   *host.RestartPolicy
	idle      *idle.Controller
}

// NewRegistry 用本次启动的固定数据目录与内存配置创建空登记表。
func NewRegistry(store *state.Store, dir string, configs map[string]json.RawMessage) *Registry {
	return &Registry{store: store, dir: dir, pluginConfigs: configs}
}

// NewInstances 绑定实例归属与默认实例的发布目标。
func NewInstances(adapters *adapter.Registry, configured map[string]settings.AdapterSettings) *Instances {
	return &Instances{adapters: adapters, runtimeAdapters: configured, stoppedInstances: make(map[[2]string]bool)}
}

// New 为每个 Core 建立独立队列，所有唤醒与实例操作共用它。
func New(lifetime context.Context, stopping <-chan struct{}, registry *Registry, instances *Instances,
	bindings *Bindings, startup Startup, file *settings.File, values tune.Values, countWake func(string, string),
) *Controller {
	queue := &Queue{operations: make(chan operation), stopping: stopping}
	c := &Controller{
		Registry: registry, Instances: instances, Queue: queue, Bindings: bindings,
		startup: startup, settings: file, values: values, lifetime: lifetime,
		exits: make(chan componentExit), restart: host.NewRestartPolicy(values), idle: idle.New(values),
	}
	queue.applySleep = c.ApplySleep
	instances.registry, instances.queue, instances.settings = registry, queue, file
	bindings.registry = registry
	bindings.waker = supervisor.NewWaker(supervisor.WakeOptions{
		Store: registry.store.Component, Global: startup.Global,
		QueueRequests: values.WakeQueueRequests, QueueBytes: values.WakeQueueBytes,
		Start: c.startWake, Count: countWake,
	})
	return c
}

// SetHTTP 在启动组件之前安装 HTTP 分发表。
func (c *Bindings) SetHTTP(proxy *httpproxy.Server) { c.http = proxy }

// SetDevelopment 保存已经核对的开发描述，供本次启动与后续恢复复用。
func (c *Registry) SetDevelopment(entry launch.Development) {
	if entry.Manifest.Pages != nil {
		entry.PageRevision = rand.Text()
	}
	c.development.Store(entry.Manifest.ID, entry)
}

// Development 返回组件最近登记的开发描述，调用方只读其中的共享资源。
func (c *Registry) Development(id string) (launch.Development, bool) {
	value, ok := c.development.Load(id)
	if !ok {
		return launch.Development{}, false
	}
	return value.(launch.Development), true
}

// current 返回当前操作拥有的槽；读取方在运行队列或启动期内。
func (c *Registry) current(id string) *runningComponent {
	value, _ := c.slots.Load(id)
	running, _ := value.(*runningComponent)
	return running
}

// startGate 检查现有槽的所有权，保留无法清理的原因。
func (c *Registry) startGate(id string) error {
	if running := c.current(id); running != nil {
		if running.cleanupErr != nil {
			return fmt.Errorf("component %s still owns runtime resources: %w", id, running.cleanupErr)
		}
		return fmt.Errorf("component %s already owns a runtime slot", id)
	}
	return nil
}

// reserve 登记本次取得的资源；调用方已通过启动检查，或由 Journal 确认旧运行槽已归还。
func (c *Registry) reserve(r *runningComponent) {
	c.failures.Delete(r.id)
	c.publish(r)
	c.slots.Store(r.id, r)
}

// acquireProcess 让 Supervisor 在取得监听或进程资源时登记当前候选。
func (c *Registry) acquireProcess(r *runningComponent) func(*supervisor.Prepared) {
	return func(prepared *supervisor.Prepared) {
		r.prepared = prepared
		if c.current(r.id) == r {
			c.publish(r)
			return
		}
		c.reserve(r)
	}
}

// LaunchNative 启动给定 Native 描述并发布 Session 绑定，资源仍归运行槽。
func (c *Controller) LaunchNative(ctx context.Context, in component.Install, spec supervisor.Spec, configuration, instance *configschema.Schema) (router.Caller, *process.Process, error) {
	if err := c.Registry.startGate(in.PluginID); err != nil {
		return router.Caller{}, nil, err
	}
	schemas := componentOptionSchemas{config: configuration, adapter: instance}
	r := &runningComponent{id: in.PluginID, install: in, caller: router.NewCaller(in.PluginID, spec.GenerationID), schemas: schemas}
	spec.Handler = c.Bindings.handler(r, in)
	spec.ObserveRejected = c.Bindings.rejectionObserver(r)
	if err := c.launch(ctx, r, spec); err != nil {
		return r.caller, nil, err
	}
	return r.caller, r.process.Process, c.Bindings.attach(ctx, r)
}

// launch 启动 Native 实例，返回时本次资源已移交或可由原准备句柄继续清理。
func (c *Controller) launch(ctx context.Context, r *runningComponent, spec supervisor.Spec) error {
	spec.Acquired = c.Registry.acquireProcess(r)
	spec.Detach = func() { c.Bindings.detach(r) }
	running, err := supervisor.Launch(ctx, c.Registry.store.Component, spec)
	if err != nil {
		r.attachment.Complete(err)
	}
	if running != nil {
		c.handoff(r, running)
	} else {
		c.settlePreparation(r)
	}
	return err
}

// handoff 将已经从 Supervisor 交接的 Session 发布到原运行槽。
func (c *Controller) handoff(r *runningComponent, running *supervisor.Running) {
	r.prepared = nil
	r.process, r.instance = running, running.Instance
	c.Registry.publish(r)
}

// settlePreparation 根据准备操作的结果归还槽或保留资源门禁。
func (c *Controller) settlePreparation(r *runningComponent) {
	if r.prepared == nil {
		return
	}
	if r.prepared.Pending() {
		r.cleanupErr = r.prepared.CleanupError()
		c.Registry.publish(r)
	} else {
		c.release(r)
	}
}

// release 归还已清空的运行槽，并保留提交后诊断。
func (c *Controller) release(r *runningComponent) {
	r.released = true
	if c.Registry.slots.CompareAndDelete(r.id, r) && r.failure != nil {
		c.Registry.failures.Store(r.id, r.failure)
	}
}

// Start 按开发描述或 Active 恢复指定组件；由当前运行操作直接调用。
func (c *Controller) Start(ctx context.Context, id string) error {
	if c.Registry.State(id) == host.StateActivated.String() {
		return nil
	}
	if err := c.Stop(id, pb.StopReason_STOP_REASON_RESTART); err != nil {
		return err
	}
	if entry, exists := c.Registry.Development(id); exists {
		return c.StartDevelopment(ctx, entry)
	}
	in, err := c.Registry.store.Component.GetInstall(ctx, id)
	if err != nil {
		return err
	}
	if started, err := c.startReinstalled(ctx, in); started || err != nil {
		return err
	}
	return c.Restore(ctx, in, false)
}

// Restore 恢复安装组件；已提交失败按调用入口保留诊断或停止，候选交接结果保持权威。
func (c *Controller) Restore(ctx context.Context, in component.Install, retainFailure bool) error {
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
func (c *Controller) Restart(ctx context.Context, entry launch.Development) error {
	if err := packages.CheckProtocol(entry.Manifest); err != nil {
		return err
	}
	if err := c.Stop(entry.Manifest.ID, pb.StopReason_STOP_REASON_RESTART); err != nil {
		return err
	}
	c.Registry.SetDevelopment(entry)
	return c.Start(ctx, entry.Manifest.ID)
}

// Enable 复核运行门禁并恢复 Journal，随后启动原提交代次或已登记的开发描述。
func (c *Controller) Enable(ctx context.Context, id string) error {
	return c.Queue.Do(ctx, func(ctx context.Context) error { return c.enable(ctx, id) })
}

// enable 在运行队列内恢复并启动组件，供启用和重启共用。
func (c *Controller) enable(ctx context.Context, id string) error {
	if running := c.Registry.current(id); running != nil && running.cleanupErr != nil {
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
func (c *Controller) RestartManaged(ctx context.Context, id string) error {
	return c.DoReload(ctx, id, func(ctx context.Context) error {
		if err := c.Stop(id, pb.StopReason_STOP_REASON_RESTART); err != nil {
			return err
		}
		return c.enable(ctx, id)
	})
}
