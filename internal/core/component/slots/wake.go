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

// AcquireActivity 为 c 对应的 Session 登记活动引用并返回释放函数，不唤醒组件。
// 开发组件、Adapter 和 WebUI 不会因空闲停止，返回不做任何事的释放函数。Session 已解除绑定时返回 UNAVAILABLE。
func (a *Controller) AcquireActivity(c router.Caller) (func(), error) {
	if _, ok := a.Bindings.Router.PluginFor(c); !ok {
		return nil, &wire.CallError{ErrorInfo: &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_UNAVAILABLE, SafeMessage: "plugin Session is no longer bound"}}
	}
	if session, ok := a.Bindings.wakeSessions.Load(c); ok {
		return a.Bindings.waker.AcquireActivity(c.PluginID, session.(*wire.Session))
	}
	return func() {}, nil // 开发组件、Adapter 与 WebUI 不会因空闲停止，无需登记。
}

// EnsureActive 让组件可以接收一次调用，休眠时先唤醒它。调用方在调用结束后执行返回的释放函数；返回错误时它为 nil。
// n 是等待期间计入预算的载荷字节数。
//
// 行为取决于 ctx：Router 为根事件加上标记（见 [router.IsHandlerAdmission]），重载期间会等待；
// 没有标记时重载期间不等待，见 [supervisor.Waker.EnsureDependency]。Adapter 和 WebUI 直接使用当前 Session。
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
		// 状态写入留在运行队列内，以便在关闭状态库前完成。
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

		// SUSPENDED 表示旧进程树已确认退出，可以直接恢复；休眠期间已到期的任务继续保留。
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
