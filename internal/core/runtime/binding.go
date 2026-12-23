package runtime

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"sync"
	"sync/atomic"
	"time"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/adapter/remote"
	"github.com/AlonaBot/AlonaBot/internal/core/host"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/core/supervisor"
	"github.com/AlonaBot/AlonaBot/internal/inproc"
	"github.com/AlonaBot/AlonaBot/internal/wire"
)

// runningComponent 保存一次外部进程或同进程 Session，退出观察者结束后才由 Core 替换。
type runningComponent struct {
	adapterFixture *inproc.AdapterFixture
	activity       bool // installedSpec 显式绑定 Waker 的进程；原 Launch 调用保持原活动路径。
	id             string
	install        component.Install // 独立进程恢复时复用安装身份与已提交代次。
	caller         router.Caller
	instance       *host.Instance
	process        *supervisor.Running // 仅独立进程设置。
	remote         *remote.Process
	listener       net.Listener
	conn           *wire.Conn
	finished       chan struct{} // SDK goroutine 返回后关闭，并发布 runErr。
	runErr         error
	startCanceled  bool // 启动取消后关闭连接，SDK 随之返回的断连错误不算清理失败。
	schemas        componentOptionSchemas
	startedAt      time.Time
	prepared       *supervisor.Prepared
	watched        bool
	exitCleanup    *exitCleanup // 队列登记的退出清理，显式停止可接收同一结果。
	bound          bool         // 已发布的业务绑定由本槽直接撤销。
	stopping       bool         // 显式停止已经接纳。
	stopReason     pb.StopReason
	committed      bool // 本次 Journal 已提交，即使同步编辑快照失败也交回本代次。
	view           atomic.Pointer[projection]
	failure        error // 提交后激活或装配错误。
	cleanupErr     error
	released       bool
	attached       chan struct{} // 本 Session 的 Router/Scheduler 装配完成后关闭，发布 attachErr。
	attachErr      error
	attachment     sync.Once
}

// exited 返回资源运行端的首次退出信号。
func (r *runningComponent) exited() <-chan struct{} {
	if r.process != nil {
		return r.process.Process.Exited()
	}
	if r.prepared != nil {
		return r.prepared.Process().Exited()
	}
	return r.finished
}

// Exited 在 SDK 入口返回并交还资源后关闭。
func (r *runningComponent) Exited() <-chan struct{} { return r.finished }

// WaitTree 等待同进程入口返回，截止时仍占用资源则返回 false。
func (r *runningComponent) WaitTree(deadline time.Time) (bool, error) {
	timer := time.NewTimer(time.Until(deadline))
	defer timer.Stop()
	select {
	case <-r.finished:
		return true, nil
	case <-timer.C:
		return false, nil
	}
}

// KillTree 报告超过停止预算的同进程组件。
func (r *runningComponent) KillTree() error {
	select {
	case <-r.finished:
		return nil
	default:
		return fmt.Errorf("in-process component %s did not exit within STOP_TOTAL", r.id)
	}
}

// rejectionObserver 保留实际拒绝阶段并使用已认证的调用者身份。
func (a *Runtime) rejectionObserver(r *runningComponent) func(context.Context, *wire.Inbound, string, pb.ErrorCode) {
	return func(ctx context.Context, in *wire.Inbound, stage string, code pb.ErrorCode) {
		a.mux.RecordRejected(ctx, r.caller, in, stage, code)
	}
}

// handler 为当前 Session 装配共享服务和 Adapter 私有服务，并绑定其真实进程状态。
func (a *Runtime) handler(r *runningComponent, install component.Install) wire.Handler {
	// 1. 为共享服务绑定 Session 身份，在需要装配结果的入口等待发布信号。
	r.attached = make(chan struct{})
	bound := a.mux.For(r.caller)
	observeRejected := a.rejectionObserver(r)
	shared := func(ctx context.Context, in *wire.Inbound) wire.Response {
		reject := func(code pb.ErrorCode, message string) wire.Response {
			observeRejected(ctx, in, "session_attachment", code)
			return wire.Response{Err: &pb.ErrorInfo{Code: code, SafeMessage: message}}
		}
		if r.activity || in.Target == wire.ServiceToolSyncOperations || in.Target == wire.ServiceToolOperationPolicies {
			select { // 发布装配结果后再读取本次 Instance，覆盖插件主动发起的所有业务。
			case <-r.attached:
			case <-ctx.Done():
				return reject(pb.ErrorCode_ERROR_CODE_CANCELLED, ctx.Err().Error())
			}
			if r.attachErr != nil {
				return reject(pb.ErrorCode_ERROR_CODE_UNAVAILABLE, "plugin Session could not attach")
			}
		}

		switch in.Target {
		case wire.ServiceTaskSet, wire.ServiceTaskCancel, wire.ServiceTaskList, wire.ServiceJobPause, wire.ServiceJobResume, wire.ServiceJobStatus:
			// ACTIVATED 后读循环立即接纳请求；等待本 Session 装配，避免首请求越过发布。
			select {
			case <-r.attached:
				if r.attachErr != nil {
					return reject(pb.ErrorCode_ERROR_CODE_INTERNAL, "task services could not attach this Session")
				}
			case <-ctx.Done():
				code := pb.ErrorCode_ERROR_CODE_CANCELLED
				if errors.Is(ctx.Err(), context.DeadlineExceeded) {
					code = pb.ErrorCode_ERROR_CODE_DEADLINE_EXCEEDED
				}
				return reject(code, "task service ended while waiting for Session attachment")
			}
		}
		return bound(ctx, in)
	}

	// 2. 仅 Adapter Session 增设私有 Mux，避免固定服务名重复登记或交给其他 Session。
	if install.Role != component.RoleAdapter {
		return shared
	}
	r.remote = remote.New(remote.Options{AdapterID: install.AdapterID, PluginID: install.PluginID, Store: a.store.Chat, Registry: a.adapters, Sink: a.router, RegisterIncoming: a.media.RegisterIncoming, FixtureCapabilities: r.adapterFixture != nil})
	local := a.mux.NewPrivate()
	r.remote.Services(local)
	private := local.For(r.caller)

	return func(ctx context.Context, in *wire.Inbound) wire.Response {
		switch in.Target {
		case wire.ServiceCoreAdapterDeliver, wire.ServiceCoreAdapterCursor, wire.ServiceCoreAdapterStatus:
			return private(ctx, in)
		default:
			return shared(ctx, in)
		}
	}
}

// attach 将本次 Session 发布到业务分发表。
func (a *Runtime) attach(ctx context.Context, r *runningComponent) (err error) {
	// 1. 登记装配结果的发布动作，只有成功装配的活动进程才向唤醒方报就绪。
	enabled := true
	defer func() {
		r.completeAttachment(err)
		if err != nil {
			return
		}
		if r.activity {
			a.waker.Ready(r.process)
		}
		if enabled {
			a.scheduler.Ready(r.id)
		}
	}()

	// 2. 发布运行槽和本代次的 Schema，并绑定分发与订阅入口。
	plugin := router.FromInstance(r.instance)
	if r.activity {
		// 管理启用先启动进程，再写入启用状态；此时 Waker 仍会拒绝派发。
		enabled, err = a.store.Component.Enabled(ctx, r.id)
		if err != nil {
			return err
		}
		a.wakeSessions.Store(r.caller, r.instance.Session)
		plugin = router.WithActivity(plugin, func() (func(), error) { return a.waker.AcquireActivity(r.id, r.instance.Session) })
	}
	r.bound = true
	a.publish(r)
	r.schemas.generation = r.caller.GenerationID
	a.schemas.Store(r.id, r.schemas)
	a.router.Attach(plugin, r.caller)
	a.pubsub.Attach(plugin, r.caller)

	// 3. 同进程组件需在此绑定 HTTP 与调度；Adapter 最后恢复实例绑定。
	if r.process == nil {
		if a.http != nil && r.instance.HTTPListener != nil {
			a.http.Bind(r.id, r.instance.GenerationID, r.instance.HTTPListener, r.instance.HTTPProxyToken, r.instance.Routes, r.install.Role)
		}
		if err := a.scheduler.Attach(ctx, plugin, a.scheduler.Now()); err != nil {
			a.detach(r)
			return fmt.Errorf("attach scheduler: %w", err)
		}
	}

	if r.remote != nil {
		return r.remote.Bind(ctx, r.instance, r.caller)
	}
	return nil
}

// completeAttachment 发布本次装配的唯一结果，供业务请求读取；握手尚未创建入口时没有等待者。
func (r *runningComponent) completeAttachment(err error) {
	if r.attached != nil {
		r.attachment.Do(func() {
			r.attachErr = err
			close(r.attached)
		})
	}
}

// detach 撤销当前槽已经发布的业务入口，允许 Supervisor 在逐插件锁内直接调用。
func (a *Runtime) detach(r *runningComponent) {
	if a.current(r.id) != r || !r.bound {
		return
	}
	r.bound = false
	a.router.Detach(r.id)
	a.pubsub.Detach(r.id)
	if r.process == nil {
		a.scheduler.Detach(r.id)
	}
	if a.http != nil {
		a.http.Unbind(r.id, r.instance.GenerationID, r.instance.HTTPProxyToken)
	}
	if r.remote != nil {
		r.remote.Unbind()
	}
	a.wakeSessions.Delete(r.caller)
	a.broker.Release(r.caller)
	if err := a.messages.Release(r.caller); err != nil {
		slog.Error(fmt.Sprintf("Failed to release reply decorations for component %s: %v", r.id, err), "plugin_id", r.id, "error", err)
	}
	a.media.ReleaseSession(r.caller.SessionKey)
}
