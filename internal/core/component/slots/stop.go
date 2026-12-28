package slots

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strings"
	"sync"
	"time"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/component/launch"
	"github.com/AlonaBot/AlonaBot/internal/core/host"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
)

var errAttachmentAbandoned = errors.New("plugin session stopped before attachment")

// Stop 归还指定组件的运行槽，或将清理失败保留为下一次启动的门禁。
// 调用方持有运行操作；已休眠的组件也要撤销保留的调度。
func (c *Controller) Stop(id string, reason pb.StopReason) error {
	running := c.Registry.current(id)
	if running == nil {
		if reason != pb.StopReason_STOP_REASON_IDLE {
			c.Registry.failures.Delete(id)
			c.Bindings.Scheduler.Detach(id)
		}
		return nil
	}
	running.failure = nil
	return c.stop(running, time.Now(), host.NewStopTiming(c.values), reason, nil)
}

// StopManaged 处理管理停用，已休眠实例也发布 Stopped。
func (c *Controller) StopManaged(ctx context.Context, id string, reason pb.StopReason) error {
	return c.Queue.Do(ctx, func(ctx context.Context) error {
		if err := c.Stop(id, reason); err != nil || reason != pb.StopReason_STOP_REASON_DISABLE {
			return err
		}
		in, err := c.Registry.store.Component.GetInstall(ctx, id)
		if err != nil {
			return err
		}
		return c.recordRuntime(context.WithoutCancel(ctx), in, component.RuntimeStopped, reason.String())
	})
}

// stop 按当前资源种类等待退出，落盘失败随结果返回，资源归还由清理结果决定。
func (c *Controller) stop(r *runningComponent, t0 time.Time, timing host.StopTiming, reason pb.StopReason, lastActivityAt *time.Time) error {
	r.attachment.Complete(errAttachmentAbandoned)

	var preparationErr error
	if cleanup := r.exitCleanup; cleanup != nil {
		if lastActivityAt != nil {
			return nil // 已进入退出清理的槽不再发起休眠停止。
		}
		<-cleanup.done
		r.exitCleanup = nil
		preparationErr = cleanup.preparationErr
	}

	if r.prepared != nil {
		if r.prepared.Pending() {
			preparationErr = errors.Join(preparationErr, r.prepared.CloseBy(t0.Add(timing.Total)))
		}
		c.settlePreparation(r)
		if preparationErr != nil {
			return fmt.Errorf("component %s: %w", r.id, preparationErr)
		}
		return nil
	}
	if r.process == nil {
		return c.stopInProcess(r, t0, timing, reason)
	}
	var result host.StopResult
	if lastActivityAt != nil {
		result = r.process.StopIdle(t0, *lastActivityAt)
	} else {
		result = r.process.Stop(t0, reason)
	}
	if result.Cancelled || !result.Exited && result.CleanupErr == nil {
		return result.Err
	}
	r.stopping, r.cleanupErr = true, result.CleanupErr
	if result.Exited && result.CleanupErr == nil {
		// 已休眠的计划和 Waker 由 Supervisor 在退出确认后归还。
		c.release(r)
		log := slog.Info
		if reason == pb.StopReason_STOP_REASON_IDLE && !result.Killed {
			log = slog.Debug
		}
		log(fmt.Sprintf("Component %s stopped (%s, drained=%t, killed=%t)", r.id, strings.ToLower(strings.TrimPrefix(reason.String(), "STOP_REASON_")), result.Drained, result.Killed), "reason", reason.String(), "plugin_id", r.id, "drained", result.Drained, "killed", result.Killed)
	}
	if result.Err != nil {
		return fmt.Errorf("component %s: %w", r.id, result.Err)
	}
	return nil
}

// stopInProcess 停用同进程入口并等待真实 SDK 返回；超时保留运行槽和 SDK 锁。
func (c *Controller) stopInProcess(r *runningComponent, t0 time.Time, timing host.StopTiming, reason pb.StopReason) error {
	ctx := context.Background()
	var stateErr, closeErr error

	// 1. 已建立 Session 时沿用 STOPPING，握手失败时主动解除监听及传输等待。
	if !r.stopping {
		r.stopping, r.stopReason = true, reason
	}
	if r.instance != nil {
		result := r.instance.Stop(t0, reason, r, timing, host.StopHooks{
			Frozen: func(deadline time.Time) {
				stateErr = c.recordRuntime(ctx, r.install, component.RuntimeQuiescing, reason.String())
				c.Bindings.Scheduler.Drain(r.id)
				if c.Bindings.http != nil {
					c.Bindings.http.Drain(r.id, deadline)
				}
				c.Bindings.PubSub.Detach(r.id)
			},
			Stopping: func() { c.Bindings.detach(r) },
		})
		r.cleanupErr = result.CleanupErr
	} else {
		if r.conn != nil {
			closeErr = r.conn.Close()
			if errors.Is(closeErr, net.ErrClosed) {
				closeErr = nil
			}
		}
		_ = r.listener.Close()
		empty, _ := r.WaitTree(t0.Add(timing.Total))
		if !empty {
			r.cleanupErr = r.KillTree()
		}
	}
	c.Registry.publish(r)

	// 2. 已返回的入口才能归还调度和运行槽，退出错误及落盘错误分别保留。
	if r.cleanupErr == nil {
		return errors.Join(closeErr, stateErr, c.finishInProcess(r, r.stopReason))
	}
	stateErr = errors.Join(stateErr, c.recordRuntime(ctx, r.install, component.RuntimeFailed, r.cleanupErr.Error()))
	return errors.Join(closeErr, stateErr, r.cleanupErr)
}

// finishInProcess 在入口完成信号关闭后发布终态并归还资源。
func (c *Controller) finishInProcess(r *runningComponent, reason pb.StopReason) error {
	c.Bindings.detach(r)
	if r.instance != nil {
		r.instance.ObserveExit(true)
	}
	c.Bindings.Scheduler.Released(r.id)
	c.Bindings.Media.ReleaseSession(r.caller.SessionKey)
	r.cleanupErr = nil
	runErr := r.runErr
	switch {
	case r.startCanceled && runErr != nil:
		slog.Debug(fmt.Sprintf("Component %s stopped during canceled startup: %v", r.id, runErr), "plugin_id", r.id, "error", runErr)
		runErr = nil
	case c.lifetime.Err() == context.Canceled:
		runErr = launch.StartupCleanupError(runErr)
	}
	next, detail := component.RuntimeStopped, reason.String()
	if runErr != nil {
		runErr = fmt.Errorf("component %s: %w", r.id, runErr)
		next, detail = component.RuntimeFailed, runErr.Error()
	}
	stateErr := c.recordRuntime(context.Background(), r.install, next, detail)
	c.release(r)
	return errors.Join(runErr, stateErr)
}

// degrade 保留已提交代次的失败诊断，撤销入口并触发同一次退出清理。
func (c *Controller) degrade(r *runningComponent, failure error) error {
	r.attachment.Complete(failure)
	r.failure = failure
	r.instance.Degrade(failure)
	c.Bindings.detach(r)
	return r.instance.Session.Close()
}

// StopAll 共享同一个 t0 并行停止各槽，再等待退出监听和策略任务结束。
func (c *Controller) StopAll(t0 time.Time, timing host.StopTiming) (pending bool, err error) {
	pending, err = c.stopSlots(func(r *runningComponent) error {
		return c.stopDuringShutdown(r, t0, timing)
	})
	c.monitors.Wait()
	return pending, err
}

// stopDuringShutdown 停止当前槽或接收已登记的清理结果，逾期保留待清理槽。
func (c *Controller) stopDuringShutdown(r *runningComponent, t0 time.Time, timing host.StopTiming) error {
	cleanup := r.exitCleanup
	if cleanup == nil {
		return c.stop(r, t0, timing, pb.StopReason_STOP_REASON_CORE_SHUTDOWN, nil)
	}

	ctx, cancel := context.WithDeadline(context.Background(), t0.Add(timing.Total))
	defer cancel()
	select {
	case <-cleanup.done:
	case <-ctx.Done():
		// 结果与截止同时就绪时，优先使用已发布的清理证据。
		select {
		case <-cleanup.done:
		default:
			return fmt.Errorf("component %s: wait for exit cleanup: %w", r.id, ctx.Err())
		}
	}
	return c.finishShutdownExit(r)
}

// finishShutdownExit 裁决当前槽已发布的退出结果，保留未清空的资源和落盘错误。
func (c *Controller) finishShutdownExit(r *runningComponent) error {
	cleanup := r.exitCleanup
	r.exitCleanup = nil
	var err error
	if r.prepared != nil {
		c.settlePreparation(r)
		err = cleanup.preparationErr
	} else {
		c.settleProcessExit(r, cleanup.process.CleanupErr)
		err = errors.Join(cleanup.process.CleanupErr, cleanup.process.StateErr)
	}
	if err != nil {
		return fmt.Errorf("component %s: %w", r.id, err)
	}
	return nil
}

// stopSlots 并行调用各槽的停止或收尾流程，汇总错误与资源是否仍被占用。
func (c *Controller) stopSlots(stop func(*runningComponent) error) (pending bool, err error) {
	var stops sync.WaitGroup
	var mu sync.Mutex
	c.Registry.slots.Range(func(_, value any) bool {
		r := value.(*runningComponent)
		stops.Go(func() {
			stopErr := stop(r)
			mu.Lock()
			err = errors.Join(err, stopErr)
			pending = pending || !r.released
			mu.Unlock()
		})
		return true
	})
	stops.Wait()
	return pending, err
}

// FinishShutdown 接收逾期槽的退出证据；清理失败的槽继续持有 Core 资源门禁。
func (c *Controller) FinishShutdown() (released bool, err error) {
	pending, err := c.stopSlots(func(r *runningComponent) error {
		if cleanup := r.exitCleanup; cleanup != nil {
			<-cleanup.done
			return c.finishShutdownExit(r)
		}
		if r.finished != nil {
			<-r.finished
			return c.finishInProcess(r, r.stopReason)
		}
		return nil
	})
	return !pending, err
}
