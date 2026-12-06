package runtime

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"sync"
	"time"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/host"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
)

// Stop 归还指定组件的运行槽，或将清理失败保留为下一次启动的门禁。
// 调用方持有运行操作；已休眠的组件也要撤销保留的调度。
func (c *Runtime) Stop(id string, reason pb.StopReason) error {
	running := c.current(id)
	if running == nil {
		if reason != pb.StopReason_STOP_REASON_IDLE {
			c.failures.Delete(id)
			c.scheduler.Detach(id)
		}
		return nil
	}
	running.failure = nil
	return c.stop(running, time.Now(), host.NewStopTiming(c.values), reason, nil)
}

// StopManaged 处理管理停用，已休眠实例也发布 Stopped。
func (c *Runtime) StopManaged(ctx context.Context, id string, reason pb.StopReason) error {
	if err := c.Stop(id, reason); err != nil || reason != pb.StopReason_STOP_REASON_DISABLE {
		return err
	}
	in, err := c.store.GetInstall(ctx, id)
	if err != nil {
		return err
	}
	return c.recordRuntime(context.WithoutCancel(ctx), in, state.RuntimeStopped, reason.String())
}

// stop 按当前资源种类等待退出，落盘失败随结果返回，资源归还由清理结果决定。
func (c *Runtime) stop(r *runningComponent, t0 time.Time, timing host.StopTiming, reason pb.StopReason, lastActivityAt *time.Time) error {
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
		slog.Info(fmt.Sprintf("Component %s stopped", r.id), "plugin_id", r.id, "drained", result.Drained, "killed", result.Killed)
	}
	if result.Err != nil {
		return fmt.Errorf("component %s: %w", r.id, result.Err)
	}
	return nil
}

// stopInProcess 停用同进程入口并等待真实 SDK 返回；超时保留运行槽和 SDK 锁。
func (c *Runtime) stopInProcess(r *runningComponent, t0 time.Time, timing host.StopTiming, reason pb.StopReason) error {
	ctx := context.Background()
	var stateErr, closeErr error

	// 1. 已建立 Session 时沿用 STOPPING，握手失败时主动解除监听及传输等待。
	if !r.stopping {
		r.stopping, r.stopReason = true, reason
	}
	if r.instance != nil {
		result := r.instance.Stop(t0, reason, r, timing, host.StopHooks{
			Frozen: func(deadline time.Time) {
				stateErr = c.recordRuntime(ctx, r.install, state.RuntimeQuiescing, reason.String())
				c.scheduler.Drain(r.id)
				if c.http != nil {
					c.http.Drain(r.id, deadline)
				}
				c.pubsub.Detach(r.id)
			},
			Stopping: func() { c.detach(r) },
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
	c.publish(r)

	// 2. 已返回的入口才能归还调度和运行槽，退出错误及落盘错误分别保留。
	if r.cleanupErr == nil {
		return errors.Join(closeErr, stateErr, c.finishInProcess(r, r.stopReason))
	}
	stateErr = errors.Join(stateErr, c.recordRuntime(ctx, r.install, state.RuntimeFailed, r.cleanupErr.Error()))
	return errors.Join(closeErr, stateErr, r.cleanupErr)
}

// finishInProcess 在入口完成信号关闭后发布终态并归还资源。
func (c *Runtime) finishInProcess(r *runningComponent, reason pb.StopReason) error {
	c.detach(r)
	if r.instance != nil {
		r.instance.ObserveExit(true)
	}
	c.scheduler.Released(r.id)
	c.media.ReleaseSession(r.caller.SessionKey)
	r.cleanupErr = nil
	runErr := r.runErr
	if c.lifetime.Err() == context.Canceled {
		runErr = StartupCleanupError(runErr)
	}
	next, detail := state.RuntimeStopped, reason.String()
	if runErr != nil {
		runErr = fmt.Errorf("component %s: %w", r.id, runErr)
		next, detail = state.RuntimeFailed, runErr.Error()
	}
	stateErr := c.recordRuntime(context.Background(), r.install, next, detail)
	c.release(r)
	return errors.Join(runErr, stateErr)
}

// degrade 保留已提交代次的失败诊断，撤销入口并触发同一次退出清理。
func (c *Runtime) degrade(r *runningComponent, failure error) error {
	r.failure = failure
	r.instance.Degrade(failure)
	c.detach(r)
	return r.instance.Session.Close()
}

// StopAll 停止各组件并等待退出观察者归还；全部停止沿用同一个 t0。
func (c *Runtime) StopAll(t0 time.Time, timing host.StopTiming) (pending bool, err error) {
	c.monitors.Wait()
	var stops sync.WaitGroup
	var mu sync.Mutex
	c.slots.Range(func(_, value any) bool {
		r := value.(*runningComponent)
		stops.Go(func() {
			stopErr := c.stop(r, t0, timing, pb.StopReason_STOP_REASON_CORE_SHUTDOWN, nil)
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

// FinishShutdown 等待仍在执行的同进程入口返回；未归还的进程树继续持有 Core 资源门禁。
func (c *Runtime) FinishShutdown() (released bool, err error) {
	released = true
	c.slots.Range(func(_, value any) bool {
		r := value.(*runningComponent)
		if r.finished == nil {
			released = false
			return true
		}
		<-r.finished
		err = errors.Join(err, c.finishInProcess(r, r.stopReason))
		return true
	})
	return released, err
}
