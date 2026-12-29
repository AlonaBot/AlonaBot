package supervisor

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/host"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
)

// WakeOptions 绑定当前 Core 的状态、共享预算与完整启动入口。
type WakeOptions struct {
	Store         *component.Store
	Global        *wire.Budget                                    // 等待中的载荷同时占用的 Core 总预算。
	QueueRequests int                                             // 每个插件最多同时等待的请求数。
	QueueBytes    int64                                           // 每个插件等待中的载荷字节上限。
	Start         func(context.Context, string) (*Running, error) // 使用 Core 生命周期，返回前完成全部业务绑定。
	Count         func(pluginID string, reason string)            // 可选；在活动锁外同步累加内存计数。
}

// Waker 唤醒休眠的插件，并记录每个插件当前 Session 的活动引用。每个 Core 只创建一个。
// 同一插件的并发请求共用一次启动。登记引用和登记停止都在 mu 内进行，所以不会停掉刚接到工作的 Session；
// 启动、数据库访问和等待都在锁外。释放函数只影响取得引用时的那个 Session，换了新 Session 也不会误减。
type Waker struct {
	opt     WakeOptions
	mu      sync.Mutex
	plugins map[string]*wakePlugin
}

type wakePlugin struct {
	changed           chan struct{} // 状态改变后关闭再替换，广播给全部等待者。
	current           *activitySession
	waking            bool        // 共享启动正在进行。
	reload            *reloadWait // 非 nil 表示正在重载。
	handlers          int         // 已接纳的根事件，包含准备媒体到 Handler 返回的区间。
	failure           error       // 最近一次启动失败；下一次启动开始前，等待唤醒的请求直接返回它。
	coldStarts        []time.Time
	coldStartSequence uint64 // 实际启动总序号，历史回收后保持单调。
	count             int    // 正在等待的请求数。
	bytes             int64  // 正在等待的载荷字节数。
}

// NewWaker 为一个 Core 创建唯一的唤醒与活动所有者。
func NewWaker(opt WakeOptions) *Waker {
	return &Waker{opt: opt, plugins: make(map[string]*wakePlugin)}
}

// plugin 读取或创建插件的唤醒状态。调用方须持有 w.mu。
func (w *Waker) plugin(id string) *wakePlugin {
	p := w.plugins[id]
	if p == nil {
		p = &wakePlugin{changed: make(chan struct{})}
		w.plugins[id] = p
	}
	return p
}

// notify 关闭本轮变更通知并创建下一轮通道。调用方须持有 w.mu。
func (p *wakePlugin) notify() {
	close(p.changed)
	p.changed = make(chan struct{})
}

type reloadWait struct {
	drained chan struct{}
	done    chan struct{}
}

// BeginReload 标记组件开始重载，此后新的根事件等待重载结束。同一组件已有重载时先等它结束。
// 返回的通道在已接纳的根事件全部结束后关闭。调用方要先等它关闭再进入运行队列，因为未结束的 Handler 可能还要通过队列唤醒依赖的组件。
// 返回的函数结束重载并让等待者重新核对状态，调用方必须恰好调用一次。ctx 结束时返回错误，不留下重载标记。
func (w *Waker) BeginReload(ctx context.Context, id string) (<-chan struct{}, func(), error) {
	w.mu.Lock()
	p := w.plugin(id)
	for p.reload != nil {
		done := p.reload.done
		w.mu.Unlock()
		select {
		case <-ctx.Done():
			return nil, nil, ctx.Err()
		case <-done:
		}
		w.mu.Lock()
	}
	defer w.mu.Unlock()
	wait := &reloadWait{drained: make(chan struct{}), done: make(chan struct{})}
	p.reload = wait
	if p.handlers == 0 {
		close(wait.drained)
	}
	p.notify()
	return wait.drained, func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		p.reload = nil
		close(wait.done)
		p.notify()
	}, nil
}

// admitHandler 在 w.mu 下登记根事件。排空只等待这些事件，避免把依赖调用和长期订阅算入其中。
func (w *Waker) admitHandler(p *wakePlugin, release func()) func() {
	p.handlers++
	return sync.OnceFunc(func() {
		release()
		w.mu.Lock()
		defer w.mu.Unlock()
		p.handlers--
		if p.handlers == 0 && p.reload != nil {
			close(p.reload.drained)
		}
	})
}

// EnsureActive 让插件可以接收一个根事件：休眠时唤醒，重载时等待，就绪后登记活动引用并返回释放函数。
// 调用方在事件结束后释放，重复释放无效果；返回错误时释放函数为 nil。
// ctx 结束只取消本次等待，已经开始的启动继续为其他等待者进行。payloadBytes 只在需要等待时占用预算。
//
// 插件停用、卸载或没有已提交代次时返回 FAILED_PRECONDITION，等待条数或字节超出预算时返回 RESOURCE_EXHAUSTED，
// 当前状态无法唤醒时返回 UNAVAILABLE；启动失败时返回启动的错误。
func (w *Waker) EnsureActive(ctx context.Context, pluginID string, payloadBytes int64) (func(), error) {
	return w.ensureActive(ctx, pluginID, payloadBytes, true)
}

// EnsureDependency 与 [Waker.EnsureActive] 相同，但调用来自根事件以外的入口，例如插件调用其他组件的 Service、HTTP 请求和定时任务。
// 重载期间仍可使用尚在工作的旧 Session；旧 Session 停止后立即返回 UNAVAILABLE，不等重载结束，因为重载可能正在等这次调用返回。
func (w *Waker) EnsureDependency(ctx context.Context, pluginID string, payloadBytes int64) (func(), error) {
	return w.ensureActive(ctx, pluginID, payloadBytes, false)
}

// ensureActive 反复核对状态，直到取得活动引用、返回错误或 ctx 结束；整个等待只占用一次预算，返回前归还。
// handler 为 true 表示根事件，重载期间等待；为 false 时重载期间不等待。开发组件只登记根事件，不登记活动引用。
func (w *Waker) ensureActive(ctx context.Context, pluginID string, payloadBytes int64, handler bool) (release func(), err error) {
	queued := false
	dropReason := ""
	defer func() {
		if queued {
			w.mu.Lock()
			p := w.plugin(pluginID)
			p.count--
			p.bytes -= payloadBytes
			w.opt.Global.Release(payloadBytes)
			w.mu.Unlock()
			if err != nil {
				if dropReason == "" {
					switch {
					case errors.Is(err, context.DeadlineExceeded):
						dropReason = "deadline"
					case errors.Is(err, context.Canceled):
						dropReason = "cancelled"
					default:
						dropReason = "dropped_other"
					}
				}
				w.count(pluginID, dropReason)
			}
		}
	}()
	for {
		w.mu.Lock()
		observed := w.plugin(pluginID).changed
		w.mu.Unlock()

		// 1. 在等待之前及每次唤醒后复核管理意图和已提交代次。
		if err := ctx.Err(); err != nil {
			return nil, wakeContextError(err)
		}
		in, err := w.opt.Store.GetInstall(ctx, pluginID)
		if err != nil {
			return nil, err
		}
		development := handler && in.Source == component.DevelopmentSource
		if in.Uninstalled || !in.UsesRouteSnapshot() && !development {
			return nil, wakeError(pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, "plugin has no installed independent runtime")
		}
		enabled, err := w.opt.Store.Enabled(ctx, pluginID)
		if err != nil {
			return nil, err
		}
		if !enabled {
			return nil, wakeError(pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, "plugin is disabled")
		}
		generation, err := w.opt.Store.Active(ctx, pluginID)
		if err != nil {
			return nil, err
		}
		if generation == "" {
			return nil, wakeError(pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, "plugin has no committed generation")
		}
		status, err := w.opt.Store.RuntimeStatus(ctx, pluginID)
		if err != nil {
			return nil, err
		}

		// 2. 在 w.mu 内核对并登记引用。停止也在同一把锁内登记，两者不会同时成功。
		w.mu.Lock()
		p := w.plugin(pluginID)
		if observed != p.changed {
			w.mu.Unlock()
			continue // 数据库读取期间发生了生命周期交接，重新取得一致的状态。
		}
		if err := ctx.Err(); err != nil {
			w.mu.Unlock()
			return nil, wakeContextError(err)
		}
		reload := p.reload
		current := p.current
		ready := development || current != nil && current.ready && !current.stopping &&
			current.running.Instance.GenerationID == generation && current.active()
		if (reload == nil || !handler) && status.State == component.RuntimeActive && ready {
			release := func() {}
			if !development {
				release = w.acquire(current)
			}
			if handler {
				release = w.admitHandler(p, release)
			}
			w.mu.Unlock()
			return release, nil
		}
		if reload != nil && !handler {
			w.mu.Unlock()
			return nil, wakeError(pb.ErrorCode_ERROR_CODE_UNAVAILABLE, "plugin is reloading")
		}
		if reload == nil && p.failure != nil {
			err := p.failure
			dropReason = "dropped_failed"
			w.mu.Unlock()
			return nil, err
		}
		// ACTIVE 可能先于 Session 登记可见；共享启动尚未交接时继续使用同一等待队列。
		waitable := reload != nil || !development && (status.State == component.RuntimeSuspended || status.State == component.RuntimeWaking ||
			status.State == component.RuntimeActive && (p.current != nil || p.waking) ||
			status.State == component.RuntimeQuiescing && p.current != nil && p.current.idleStop)
		if !waitable {
			w.mu.Unlock()
			return nil, wakeError(pb.ErrorCode_ERROR_CODE_UNAVAILABLE, fmt.Sprintf("plugin runtime is %s: %s", status.State, status.Reason))
		}

		// 3. 每份等待载荷只预留一次；取消、失败和就绪走同一个归还出口。
		if !queued {
			reason := ""
			metricReason := ""
			switch {
			case p.count >= w.opt.QueueRequests:
				reason = "wake request queue is full"
				metricReason = "dropped_queue"
			case payloadBytes > w.opt.QueueBytes-p.bytes:
				reason = "wake payload queue is full"
				metricReason = "dropped_bytes"
			case !w.opt.Global.Acquire(payloadBytes):
				reason = "Core global payload budget is full"
				metricReason = "dropped_budget"
			}
			if reason != "" {
				w.mu.Unlock()
				w.count(pluginID, metricReason)
				slog.Warn(fmt.Sprintf("Rejected a wake request for component %s: %s", pluginID, reason), "plugin_id", pluginID, "reason", reason)
				return nil, wakeError(pb.ErrorCode_ERROR_CODE_RESOURCE_EXHAUSTED, reason)
			}
			p.count++
			p.bytes += payloadBytes
			queued = true
		}
		if reload != nil {
			w.mu.Unlock()
			select {
			case <-ctx.Done():
				return nil, wakeContextError(ctx.Err())
			case <-reload.done:
				continue // 重载失败但旧代次已恢复时，仍由旧代次处理。
			}
		}
		if status.State == component.RuntimeSuspended && p.current == nil && !p.waking {
			p.waking, p.failure = true, nil
			// 启动不继承首个等待者的取消与期限；Start 装配方绑定 Core 生命周期。
			go w.start(context.WithoutCancel(ctx), pluginID, p)
		}
		changed := p.changed
		w.mu.Unlock()
		select { // 每个等待者独立退出，共享启动继续服务其余等待者。
		case <-ctx.Done():
			return nil, wakeContextError(ctx.Err())
		case <-changed:
		}
	}
}

// start 执行共享唤醒并确认启动完成绑定，随后发布成功或失败并唤醒等待者。
func (w *Waker) start(ctx context.Context, id string, p *wakePlugin) {
	w.count(id, "started")
	running, err := w.opt.Start(ctx, id)
	w.mu.Lock()
	if err == nil && (p.current == nil || p.current.running != running || !p.current.ready) {
		err = wakeError(pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, "plugin startup returned before complete binding")
	}
	w.mu.Unlock()
	if err != nil {
		err = wakeFailure(err)
		w.count(id, "failed")
	} else {
		w.count(id, "ready")
	}
	w.mu.Lock()
	p.waking, p.failure = false, err
	p.notify()
	w.mu.Unlock()
}

// count 在已配置回调时记录唤醒计数及对应诊断。
func (w *Waker) count(id, reason string) {
	if w.opt.Count != nil {
		w.opt.Count(id, reason)

		var message string
		switch reason {
		case "cold_start":
			message = "recorded a cold start"
		case "started":
			message = "started a shared wake"
		case "ready":
			message = "completed its shared wake"
		case "failed":
			message = "failed to complete its shared wake"
		case "deadline":
			message = "released a waiting request after its deadline elapsed"
		case "cancelled":
			message = "released a cancelled waiting request"
		case "dropped_queue":
			message = "rejected a request because its wake request queue is full"
		case "dropped_bytes":
			message = "rejected a request because its wake payload queue is full"
		case "dropped_budget":
			message = "rejected a request because the Core payload budget is full"
		case "dropped_failed":
			message = "released a waiting request because the component has failed"
		case "dropped_other":
			message = "released a waiting request after its admission failed"
		}

		slog.Debug(fmt.Sprintf("Wake activity for component %s: %s", id, message), "plugin_id", id, "reason", reason)
	}
}

// preparing 在新一轮启动或候选准备且尚无当前 Session 时，清除上一轮失败并通知等待者。
func (w *Waker) preparing(id string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.plugin(id)
	if p.current == nil {
		p.failure = nil
		p.notify()
	}
}

// failed 在尚无可继续服务的当前 Session 时发布启动失败，供共享唤醒的等待者读取。
func (w *Waker) failed(id string, err error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.plugin(id)
	if p.current == nil || p.current.stopping {
		p.failure = wakeFailure(err)
		p.notify()
	}
}

// wakeFailure 将启动失败映射为唤醒协议错误并保留原始错误链。
func wakeFailure(err error) error {
	var validation *validate.Error
	var phase *host.PhaseError
	if errors.As(err, &validation) {
		return errors.Join(wakeError(validation.Code, validation.Message), err)
	}
	if errors.As(err, &phase) {
		return errors.Join(wakeError(phase.Code, err.Error()), err)
	}
	return err
}

// wakeError 构造带指定错误码的唤醒失败。
func wakeError(code pb.ErrorCode, message string) error {
	return &wire.CallError{ErrorInfo: &pb.ErrorInfo{Code: code, SafeMessage: message}}
}

// wakeContextError 将调用上下文结束转换为取消或期限错误，并保留原始原因。
func wakeContextError(err error) error {
	code := pb.ErrorCode_ERROR_CODE_CANCELLED
	if errors.Is(err, context.DeadlineExceeded) {
		code = pb.ErrorCode_ERROR_CODE_DEADLINE_EXCEEDED
	}
	return errors.Join(wakeError(code, err.Error()), err)
}
