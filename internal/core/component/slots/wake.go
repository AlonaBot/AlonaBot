package slots

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/host"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/core/supervisor"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
)

// AcquireActivity 取得当前 Session 的活动引用，不唤醒实例。
func (a *Controller) AcquireActivity(c router.Caller) (func(), error) {
	if _, ok := a.Bindings.Router.PluginFor(c); !ok {
		return nil, &wire.CallError{ErrorInfo: &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_UNAVAILABLE, SafeMessage: "plugin Session is no longer bound"}}
	}
	if session, ok := a.Bindings.wakeSessions.Load(c); ok {
		return a.Bindings.waker.AcquireActivity(c.PluginID, session.(*wire.Session))
	}
	return func() {}, nil // 常驻开发组件、Adapter 与 WebUI 保持原生命周期。
}

// EnsureActive 等待当前组件的完整绑定并取得活动引用。
func (a *Controller) EnsureActive(ctx context.Context, id string, n int64) (func(), error) {
	handler := router.IsHandlerAdmission(ctx)
	_, development := a.Registry.Development(id)
	if caller, ok := a.Bindings.Router.Caller(id); ok && (!handler || !development) {
		// WebUI 和 Adapter 没有唤醒入口，直接使用当前 Session。
		if _, tracked := a.Bindings.wakeSessions.Load(caller); !tracked {
			return a.AcquireActivity(caller)
		}
	}
	if handler {
		return a.Bindings.waker.EnsureActive(ctx, id, n)
	}
	return a.Bindings.waker.EnsureDependency(ctx, id, n)
}

// startWake 复用运行队列和原代次启动；共享启动的期限只受 Core 生命周期与原阶段预算约束。
// 单个等待请求的取消不终止共享启动。
func (c *Controller) startWake(_ context.Context, id string) (*supervisor.Running, error) {
	var process *supervisor.Running
	err := c.Queue.Do(c.lifetime, func(ctx context.Context) (err error) {
		// 1. 唤醒失败且 Core 尚未取消时，撤销调度并尝试记录运行失败。
		// 状态持久化留在 Core 串行生命周期内，关闭状态库前交还清理权。
		defer func() {
			if err == nil || ctx.Err() != nil {
				return
			}
			status, readErr := c.Registry.store.Component.RuntimeStatus(ctx, id)
			// 仅将 Suspended 或 Waking 改为 Failed。
			if readErr == nil && (status.State == component.RuntimeSuspended || status.State == component.RuntimeWaking) {
				in, installErr := c.Registry.store.Component.GetInstall(ctx, id)
				readErr = installErr
				if installErr == nil {
					readErr = c.recordRuntime(ctx, in, component.RuntimeFailed, err.Error())
				}
			}

			err = errors.Join(err, readErr)
			// 在运行循环内撤销失败的休眠计划，完整启动错误仍交给 Waker 发布。
			c.Bindings.Scheduler.Detach(id)
			slog.Error(fmt.Sprintf("Failed to wake component %s: %v", id, err), "plugin_id", id, "error", err)
		}()

		// 2. 复核安装与启用意图；如果管理启动已经完成，直接借用已激活的进程。
		in, err := c.Registry.store.Component.GetInstall(ctx, id)
		if err != nil {
			return err
		}
		enabled, err := c.Registry.store.Component.Enabled(ctx, id)
		if err != nil {
			return err
		}
		if !enabled || in.Uninstalled {
			return &wire.CallError{ErrorInfo: &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, SafeMessage: "plugin is disabled or uninstalled"}}
		}

		// 管理启动可能已先完成；借用它的完整绑定，保持本次请求只交付一次。
		if running := c.Registry.current(id); running != nil && c.Registry.State(id) == host.StateActivated.String() {
			process = running.process
			return nil
		}

		// 3. 确认仍处于休眠态后才恢复原代次。
		status, err := c.Registry.store.Component.RuntimeStatus(ctx, id)
		if err != nil {
			return err
		}
		if status.State != component.RuntimeSuspended {
			return &wire.CallError{ErrorInfo: &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_UNAVAILABLE, SafeMessage: "plugin is no longer suspended"}}
		}

		// SUSPENDED 已确认旧树退出；直接恢复，保留本次正常休眠接纳的到期项。
		running, err := c.startInstalled(ctx, in)
		if running != nil {
			process = running.process
			if err != nil && running.failure == nil {
				return errors.Join(err, c.Stop(id, pb.StopReason_STOP_REASON_DISABLE))
			}
		}
		return err
	})
	return process, err
}

// Activity 返回当前组件的只读活动快照。
func (c *Controller) Activity(id string) supervisor.ActivityStatus {
	return c.Bindings.waker.Activity(id)
}
