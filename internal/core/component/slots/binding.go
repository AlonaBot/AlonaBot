package slots

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"sync/atomic"
	"time"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/adapter/remote"
	"github.com/AlonaBot/AlonaBot/internal/core/component/session"
	"github.com/AlonaBot/AlonaBot/internal/core/host"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/core/supervisor"
	"github.com/AlonaBot/AlonaBot/internal/shared/inproc"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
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
	committed      bool // 本次 Journal 已提交；即使随后同步编辑快照失败，也保留本代次继续运行。
	view           atomic.Pointer[projection]
	failure        error // 提交后激活或装配错误。
	cleanupErr     error
	released       bool
	attachment     session.Attachment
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
func (a *Bindings) rejectionObserver(r *runningComponent) func(context.Context, *wire.Inbound, string, pb.ErrorCode) {
	return func(ctx context.Context, in *wire.Inbound, stage string, code pb.ErrorCode) {
		a.Rejected(ctx, r.caller, in, stage, code)
	}
}

// handler 为同一 Caller 准备共享服务、拒绝记录和可选的 Adapter 私有服务。
func (a *Bindings) handler(r *runningComponent, install component.Install) wire.Handler {
	var private wire.Handler
	if install.Role == component.RoleAdapter {
		r.remote, private = a.Adapter(install, r.caller, r.adapterFixture != nil)
	}
	return r.attachment.Bind(r.activity, a.Shared(r.caller), private, a.rejectionObserver(r))
}

// attach 将本次 Session 发布到业务分发表。
func (a *Bindings) attach(ctx context.Context, r *runningComponent) (err error) {
	// 1. 登记装配结果的发布动作，只有成功装配的活动进程才向唤醒方报就绪。
	enabled := true
	defer func() {
		r.attachment.Complete(err)
		if err != nil {
			return
		}
		if r.activity {
			a.waker.Ready(r.process)
		}
		if enabled {
			a.Scheduler.Ready(r.id)
		}
	}()

	// 2. 发布运行槽和本代次的 Schema，并绑定分发与订阅入口。
	plugin := router.FromInstance(r.instance)
	if r.activity {
		// 管理启用先启动进程，再写入启用状态；此时 Waker 仍会拒绝派发。
		enabled, err = a.registry.store.Component.Enabled(ctx, r.id)
		if err != nil {
			return err
		}
		a.wakeSessions.Store(r.caller, r.instance.Session)
		plugin = router.WithActivity(plugin, func() (func(), error) { return a.waker.AcquireActivity(r.id, r.instance.Session) })
	}
	r.bound = true
	a.registry.publish(r)
	r.schemas.generation = r.caller.GenerationID
	a.registry.schemas.Store(r.id, r.schemas)
	a.Router.Attach(plugin, r.caller)
	a.PubSub.Attach(plugin, r.caller)

	// 3. 同进程组件需在此绑定 HTTP 与调度；Adapter 最后恢复实例绑定。
	if r.process == nil {
		if a.http != nil && r.instance.HTTPListener != nil {
			a.http.Bind(r.id, r.instance.GenerationID, r.instance.HTTPListener, r.instance.HTTPProxyToken, r.instance.Routes, r.install.Role)
		}
		if err := a.Scheduler.Attach(ctx, plugin, a.Scheduler.Now()); err != nil {
			a.detach(r)
			return fmt.Errorf("attach scheduler: %w", err)
		}
	}

	if r.remote != nil {
		return r.remote.Bind(ctx, r.instance, r.caller)
	}
	return nil
}

// detach 撤销当前槽已经发布的业务入口，允许 Supervisor 在逐插件锁内直接调用。
func (a *Bindings) detach(r *runningComponent) {
	if a.registry.current(r.id) != r || !r.bound {
		return
	}
	r.bound = false
	a.Router.Detach(r.id)
	a.PubSub.Detach(r.id)
	if r.process == nil {
		a.Scheduler.Detach(r.id)
	}
	if a.http != nil {
		a.http.Unbind(r.id, r.instance.GenerationID, r.instance.HTTPProxyToken)
	}
	if r.remote != nil {
		r.remote.Unbind()
	}
	a.wakeSessions.Delete(r.caller)
	a.ReleaseCalls(r.caller)
	if err := a.ReleaseReplies(r.caller); err != nil {
		slog.Error(fmt.Sprintf("Failed to release reply decorations for component %s: %v", r.id, err), "plugin_id", r.id, "error", err)
	}
	a.Media.ReleaseSession(r.caller.SessionKey)
}
