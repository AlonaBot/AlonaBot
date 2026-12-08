package supervisor

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"strings"
	"time"

	"github.com/AlonaBot/AlonaBot/contracts/i18n"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/host"
	"github.com/AlonaBot/AlonaBot/internal/core/process"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/wire"
)

// Prepared 持有尚未激活的候选；调用方负责 Activate 或 Close。
// 准备失败且进程树尚未清空时 Registration 为 nil，资源仍由本句柄持有。
type Prepared struct {
	Registration   *host.Prepared
	store          *component.Store
	spec           Spec
	process        *process.Process
	conn           *wire.Conn
	listener       net.Listener
	messages       *i18n.Catalog
	snapshotRoutes bool
	running        *Running // HTTP 和调度开始绑定后，与 Waker 共用同一个运行实例。
	released       bool     // 进程资源已释放或已移交 Running。
	treeExited     bool     // 领头进程与整棵树均已退出。
	cleanupErr     error
	releaseErr     error
	runtime        *runtimeRecord
	startedAt      time.Time     // process.Start 前的单调起点，跨准备与激活阶段保留。
	prepareElapsed time.Duration // host.Prepare 的实际调用区间。
}

// Activate 在提交回调成功后激活同一 Session，移交资源给返回的 Running。
// 提交后失败也返回 Degraded Running；返回 nil 时 Prepared 仍由调用方 Close。
// commit 为 nil 表示复用已提交的代次。
func (p *Prepared) Activate(ctx context.Context, commit func(context.Context) error) (*Running, error) {
	unlock := p.store.LockPlugin(p.spec.PluginID)
	defer unlock()
	return p.activate(ctx, commit, true)
}

// activate 将已准备的 Session 激活并视结果移交运行句柄。失败时按 handoffFailure 决定资源清理由谁负责。
func (p *Prepared) activate(ctx context.Context, commit func(context.Context) error, handoffFailure bool) (result *Running, err error) {
	if p.spec.Waker != nil {
		defer func() {
			if err != nil {
				p.spec.Waker.failed(p.spec.PluginID, err)
			}
		}()
	}
	if p.released || p.Registration == nil {
		return nil, errors.New("candidate session is not prepared")
	}
	stage := "activate"
	var activateElapsed time.Duration
	activateCalled := false
	defer func() {
		if err != nil {
			attrs := []any{"prepare_ns", p.prepareElapsed.Nanoseconds()}
			if activateCalled {
				attrs = append(attrs, "activate_ns", activateElapsed.Nanoseconds())
			}
			p.logStartupFailure(err, stage, attrs...)
		}
	}()
	if p.spec.NewCandidate && commit == nil {
		return p.activationFailed(ctx, nil, errors.New("candidate activation requires a commit callback"), handoffFailure)
	}
	spec := p.spec
	if !spec.NewCandidate && p.snapshotRoutes {
		if err := p.checkActiveRoutes(ctx); err != nil {
			return p.activationFailed(ctx, nil, err, false)
		}
	}
	opt := host.ActivateOptions{PluginID: spec.PluginID, GenerationID: spec.GenerationID, Handler: spec.Handler, ObserveRejected: spec.ObserveRejected, Global: spec.Global, Limits: spec.Limits, Messages: p.messages}
	activity := &activitySession{}
	if spec.Waker != nil {
		opt.RequestActivity = func(in *wire.Inbound) (func(), *pb.ErrorInfo) {
			return spec.Waker.requestActivity(activity, in)
		}
	}
	opt.Commit = commit
	activateStartedAt := time.Now()
	in, err := host.Activate(ctx, p.conn, p.Registration, opt)
	completedAt := time.Now()
	activateElapsed, activateCalled = completedAt.Sub(activateStartedAt), true
	if err != nil {
		return p.activationFailed(ctx, in, err, handoffFailure)
	}
	// ACTIVATED 已核对；完整绑定及 Ready 的等待不计入冷启动耗时。
	slog.Debug(fmt.Sprintf("Component %s completed its cold start in %s", p.spec.PluginID, completedAt.Sub(p.startedAt).Round(time.Millisecond)), append(p.coldStartAttrs(), "duration_ns", completedAt.Sub(p.startedAt).Nanoseconds(),
		"prepare_ns", p.prepareElapsed.Nanoseconds(), "activate_ns", activateElapsed.Nanoseconds())...)
	stage = "binding"
	reason := "activated"
	if spec.Bootstrap.GetDatabaseDescriptor().GetActivationReason() == pb.ActivationReason_ACTIVATION_REASON_RESUME {
		reason = "resume"
	}
	if err := p.runtime.writeIfCurrent(ctx, component.RuntimeActive, reason); err != nil {
		return p.activationFailed(ctx, in, err, handoffFailure)
	}

	// ACTIVATED 已应用后才开放 HTTP 与定时任务，绑定顺序保证首个 tick 可以访问 HTTP。
	activatedAt := time.Now()
	running := p.makeRunning(in)
	p.running = running
	plugin := router.FromInstance(in)
	if spec.Waker != nil {
		spec.Waker.register(running, activity)
		plugin = router.WithActivity(plugin, func() (func(), error) { return spec.Waker.AcquireActivity(spec.PluginID, in.Session) })
	}
	if spec.HTTP != nil && in.HTTPListener != nil {
		spec.HTTP.Bind(spec.PluginID, in.GenerationID, in.HTTPListener, in.HTTPProxyToken, in.Routes, spec.Role)
	}
	if spec.Scheduler != nil {
		if err := spec.Scheduler.Attach(ctx, plugin, activatedAt); err != nil {
			if spec.HTTP != nil && in.HTTPListener != nil {
				spec.HTTP.Unbind(spec.PluginID, in.GenerationID, in.HTTPProxyToken)
			}
			return p.activationFailed(ctx, in, err, handoffFailure)
		}
	}
	if spec.CommandsChanged != nil {
		spec.CommandsChanged()
	}
	p.released = true // 激活成功后，资源所有权移交给 Running。
	return running, nil
}

// coldStartAttrs 收集冷启动的组件、代次及已取得的进程和 Session 身份。
func (p *Prepared) coldStartAttrs() []any {
	reason := p.spec.Bootstrap.GetDatabaseDescriptor().GetActivationReason().String()
	attrs := []any{"plugin_id", p.spec.PluginID, "generation_id", p.spec.GenerationID,
		"activation_reason", strings.ToLower(strings.TrimPrefix(reason, "ACTIVATION_REASON_"))}
	if p.process != nil {
		attrs = append(attrs, "pid", p.process.Pid())
	}
	if p.Registration != nil {
		attrs = append(attrs, "session_id", hex.EncodeToString(p.Registration.SessionID))
	}
	return attrs
}

// logStartupFailure 记录启动失败阶段及可取得的协议错误分类。
func (p *Prepared) logStartupFailure(err error, stage string, attrs ...any) {
	fields := append(p.coldStartAttrs(), "stage", stage, "elapsed_ns", time.Since(p.startedAt).Nanoseconds(), "error", err)
	var phase *host.PhaseError
	var validation *validate.Error
	var call *wire.CallError
	switch {
	case errors.As(err, &phase):
		fields = append(fields, "phase", phase.Phase.String(), "code", phase.Code.String())
	case errors.As(err, &validation):
		fields = append(fields, "code", validation.Code.String())
	case errors.As(err, &call):
		fields = append(fields, "code", call.ErrorInfo.GetCode().String())
	}
	slog.Debug(fmt.Sprintf("Component %s failed to start during %s after %s: %v", p.spec.PluginID, stage, time.Since(p.startedAt).Round(time.Millisecond), err), append(fields, attrs...)...)
}

// checkActiveRoutes 将已注册路由与状态库保存的代次、构建和路由摘要比较。
func (p *Prepared) checkActiveRoutes(ctx context.Context) error {
	snapshot, err := p.store.ActiveRouteSnapshot(ctx, p.spec.PluginID)
	if err != nil {
		return fmt.Errorf("read active route snapshot: %w", err)
	}
	if snapshot.GenerationID != p.spec.GenerationID || !bytes.Equal(snapshot.BuildDigest, p.spec.BuildDigest) || !bytes.Equal(snapshot.RouteHash, p.Registration.RouteHash) {
		return &validate.Error{Code: pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, Message: "registered routes or program differ from the active route snapshot"}
	}
	return nil
}

// activationFailed 记录激活失败并降级 Session，按交接约定返回运行句柄或清理进程资源。
func (p *Prepared) activationFailed(ctx context.Context, in *host.Instance, cause error, handoff bool) (*Running, error) {
	err := errors.Join(cause, p.runtime.writeIfCurrent(context.WithoutCancel(ctx), component.RuntimeFailed, cause.Error()))
	if in != nil {
		in.Degrade(cause)
		err = errors.Join(err, in.Session.Close())
	}
	if handoff {
		if in == nil {
			return nil, err
		}
		if p.running == nil {
			p.running = p.makeRunning(in)
		}
		p.released = true
		return p.running, err
	}
	closeErr := p.close(time.Now().Add(p.spec.Stop.Total))
	if p.released {
		p.runtime.release()
	}
	return nil, errors.Join(err, closeErr)
}

// makeRunning 装配准备资源与当前 Session 的交接句柄。
func (p *Prepared) makeRunning(in *host.Instance) *Running {
	spec := p.spec
	return &Running{Instance: in, Process: p.process, StartedAt: p.startedAt.UTC(), store: p.store, pluginID: spec.PluginID, listener: p.listener, timing: spec.Stop,
		scheduler: spec.Scheduler, http: spec.HTTP, commandsChanged: spec.CommandsChanged, onDetach: spec.Detach, runtime: p.runtime, waker: spec.Waker}
}

// Close 关闭准备连接，按停止总预算等待合作退出，到期终止整棵树；确认清空后释放句柄。
// 树清空失败时保留所有权，允许调用方再次清理。
func (p *Prepared) Close() error {
	unlock := p.store.LockPlugin(p.spec.PluginID)
	defer unlock()
	return p.closeAndRecord(time.Now().Add(p.spec.Stop.Total))
}

// CloseBy 按调用方的绝对截止关闭候选，共用本次停止的进程退出和日志排空预算。
func (p *Prepared) CloseBy(deadline time.Time) error {
	unlock := p.store.LockPlugin(p.spec.PluginID)
	defer unlock()
	return p.closeAndRecord(deadline)
}

// closeAndRecord 在逐插件锁内清理候选并记录中止状态，清理失败时保留所有权。
func (p *Prepared) closeAndRecord(deadline time.Time) error {
	if p.released {
		return nil
	}

	err := p.close(deadline)
	stateErr := p.runtime.writeIfCurrent(context.Background(), component.RuntimeFailed, "candidate preparation aborted")
	if p.released {
		p.runtime.release()
	}
	return errors.Join(err, stateErr)
}

// Pending 返回准备句柄是否还持有资源。启动或交接操作归还后才读取。
func (p *Prepared) Pending() bool { return !p.released }

// Process 返回启动的进程；取得监听器但尚未取得进程时为 nil。
func (p *Prepared) Process() *process.Process { return p.process }

// CleanupError 返回未能归还准备资源的原因；调用方在当前运行操作内读取。
func (p *Prepared) CleanupError() error { return p.cleanupErr }

// close 关闭准备连接并核对退出；仅在资源交回后放弃准备句柄。
func (p *Prepared) close(deadline time.Time) error {
	if p.released || p.releaseErr != nil {
		return p.releaseErr
	}

	var closeErr error
	if p.conn != nil {
		closeErr = p.conn.Close()
		if errors.Is(closeErr, net.ErrClosed) || errors.Is(closeErr, os.ErrClosed) {
			closeErr = nil
		}
	}
	closeListener(p.listener)
	if !p.treeExited {
		empty, treeErr := p.process.WaitTree(deadline)
		if treeErr == nil && !empty {
			treeErr = p.process.KillTree()
		}
		p.cleanupErr = treeErr
		if treeErr != nil {
			return errors.Join(closeErr, treeErr)
		}
		<-p.process.Exited()
		p.treeExited = true
	}
	drainLogs(p.process, deadline)
	p.releaseErr = p.process.Release()
	p.cleanupErr = p.releaseErr
	p.released = p.cleanupErr == nil
	if p.released && p.running != nil {
		if p.spec.Scheduler != nil {
			p.spec.Scheduler.Released(p.spec.PluginID)
		}
		if p.spec.Waker != nil {
			p.spec.Waker.released(p.running)
		}
	}
	return errors.Join(closeErr, p.cleanupErr)
}
