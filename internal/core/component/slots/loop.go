package slots

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"time"

	"github.com/AlonaBot/AlonaBot/internal/core/host"
	"github.com/AlonaBot/AlonaBot/internal/core/supervisor"
	"github.com/AlonaBot/AlonaBot/internal/shared/logscope"
)

// operation 保存请求上下文和接纳后必须归还的结果。
type operation struct {
	ctx    context.Context
	apply  func(context.Context) error
	result chan operationResult
}

// operationResult 交还操作结果和需要在队列外等待的睡眠策略变化。
type operationResult struct {
	err          error
	sleepChanged bool
}

// run 执行本次队列操作，继承原请求的归属并在运行循环取消时结束。
func (op operation) run(lifetime context.Context) error {
	ctx, cancel := context.WithCancel(op.ctx)
	defer cancel()
	defer context.AfterFunc(lifetime, cancel)()
	ctx, leave := logscope.Enter(ctx)
	defer leave()
	return op.apply(ctx)
}

// Do 等待队列接纳并执行 apply。接纳后即使 ctx 取消，也等 apply 返回后才返回，
// 因为调用方随后会清理传给 apply 的暂存资源，例如待安装的程序包。
func (c *Queue) Do(ctx context.Context, apply func(context.Context) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	op := operation{ctx: ctx, apply: apply, result: make(chan operationResult, 1)}
	select {
	case c.operations <- op:
	case <-ctx.Done():
		return ctx.Err()
	case <-c.stopping:
		return errors.New("core is stopping")
	}
	result := <-op.result
	if result.sleepChanged {
		// 共享唤醒的 Start 再次进入本队列，等待必须在队列外。
		return errors.Join(result.err, c.applySleep(ctx))
	}
	return result.err
}

// componentExit 携带初次退出信号或清理结果，以及对应的槽和 Session 身份。
type componentExit struct {
	running    *runningComponent
	sessionKey string
	cleanup    *exitCleanup
}

// exitCleanup 在关闭 done 后发布 Supervisor 的清理结果；运行槽由队列或关机流程裁决。
type exitCleanup struct {
	done           chan struct{}
	preparationErr error
	process        supervisor.ExitResult
}

// observeNewSlots 为每个已交接的资源登记一次退出观察。
func (c *Controller) observeNewSlots() {
	c.Registry.slots.Range(func(_, value any) bool {
		r := value.(*runningComponent)
		if !r.watched {
			r.watched = true
			c.watch(r)
		}
		return true
	})
}

// watch 监听断链或运行端退出；同进程组件断链后继续等待，SDK 真正返回时再通知一次。
func (c *Controller) watch(r *runningComponent) {
	var disconnected <-chan struct{}
	if r.instance != nil {
		disconnected = r.instance.Session.Done()
	}
	exited := r.exited()
	event := componentExit{running: r, sessionKey: r.caller.SessionKey}
	c.monitors.Go(func() {
		select {
		case <-exited:
			c.sendExit(event)
		case <-disconnected:
			if c.sendExit(event) && r.finished != nil {
				select {
				case <-exited:
					c.sendExit(event)
				case <-c.Queue.stopping:
				}
			}
		case <-c.Queue.stopping:
		}
	})
}

// sendExit 将观察交给运行队列；关机移交后直接退出观察。
func (c *Controller) sendExit(event componentExit) bool {
	select {
	case c.exits <- event:
		return true
	case <-c.Queue.stopping:
		return false
	}
}

// Loop 接手启动期运行槽，直至 Core 取消、生命周期请求或不可恢复的退出。
func (c *Controller) Loop(ctx context.Context, shutdown <-chan struct{}, httpErrors <-chan error) error {
	// 1. 接管现有运行槽以及媒体回收和休眠检查的计时器。
	ctx, cancelLoop := context.WithCancel(ctx)
	defer cancelLoop()
	c.observeNewSlots()

	ticker := time.NewTicker(c.values.MediaTTL)
	defer ticker.Stop()
	idleTicker := time.NewTicker(IdleCheckInterval)
	defer idleTicker.Stop()

	// 2. 串行调度生命周期事件和管理操作，设置变化所需的唤醒交给循环外执行。
	publishedSleep := c.settings.Settings().Sleep
	for {
		if current := c.settings.Settings().Sleep; !reflect.DeepEqual(publishedSleep, current) {
			publishedSleep = current
			c.monitors.Go(func() {
				if err := c.ApplySleep(ctx); err != nil {
					slog.Error(fmt.Sprintf("Failed to apply published sleep settings: %v", err), "error", err)
				}
			})
		}

		select {
		case <-ctx.Done():
			return nil
		case <-shutdown:
			return nil
		case err := <-httpErrors:
			return fmt.Errorf("serve HTTP: %w", err)
		case event := <-c.exits:
			if ctx.Err() != nil {
				return nil
			}
			if err := c.handleExit(ctx, event); err != nil {
				return err
			}
			c.observeNewSlots()
		case op := <-c.Queue.operations:
			sleep := c.settings.Settings().Sleep
			err := op.run(ctx)

			c.observeNewSlots()
			publishedSleep = c.settings.Settings().Sleep
			op.result <- operationResult{err: err, sleepChanged: !reflect.DeepEqual(sleep, publishedSleep)}
		case <-ticker.C:
			c.Bindings.Media.Sweep()
		case now := <-idleTicker.C:
			if err := c.checkIdle(ctx, now); err != nil {
				slog.Error(fmt.Sprintf("Failed to check idle components: %v", err), "error", err)
			}
		}
	}
}

// handleExit 只裁决当前槽的退出，并在资源归还后应用对应的业务策略。
func (c *Controller) handleExit(ctx context.Context, event componentExit) error {
	r := event.running
	if c.Registry.current(r.id) != r || event.sessionKey != r.caller.SessionKey {
		return nil
	}
	if event.cleanup != nil {
		if r.exitCleanup == event.cleanup {
			r.exitCleanup = nil
			if r.prepared != nil {
				c.settlePreparation(r)
				if err := event.cleanup.preparationErr; err != nil {
					slog.Error(fmt.Sprintf("Failed to clear startup resources for component %s: %v", r.id, err), "plugin_id", r.id, "error", err)
				}
			} else {
				c.finishProcessExit(ctx, r, event.cleanup.process)
			}
		}
		return nil
	}
	if r.prepared != nil || r.process != nil {
		c.cleanExternalExit(event)
		return nil
	}
	if !r.stopping {
		return fmt.Errorf("component %s exited before core shutdown", r.id)
	}

	select {
	case <-r.finished:
		if err := c.finishInProcess(r, r.stopReason); err != nil {
			slog.Error(fmt.Sprintf("Failed to finish stopping component %s: %v", r.id, err), "plugin_id", r.id, "error", err)
		}
	default:
	}
	return nil
}

// cleanExternalExit 在队列内撤销业务绑定，逐插件锁和进程树清理由观察者负责。
func (c *Controller) cleanExternalExit(event componentExit) {
	r := event.running
	prepared, process := r.prepared, r.process
	cleanup := &exitCleanup{done: make(chan struct{})}
	r.exitCleanup, event.cleanup = cleanup, cleanup
	deadline := time.Now().Add(c.values.StopTotal)
	r.attachment.Complete(errAttachmentAbandoned)

	if process != nil {
		_ = r.instance.Session.Close()
		c.Bindings.detach(r)
	}

	// 清理由本槽收尾，关机时可独立等待。先发布结果，再尝试通知队列。
	go func() {
		if prepared != nil {
			cleanup.preparationErr = prepared.CloseBy(deadline)
		} else {
			cleanup.process = process.ObserveExit(nil)
		}
		close(cleanup.done)
		c.sendExit(event)
	}()
}

// finishProcessExit 发布清理失败或归还当前槽，再应用原有的异常重启策略。
func (c *Controller) finishProcessExit(ctx context.Context, r *runningComponent, result supervisor.ExitResult) {
	c.settleProcessExit(r, result.CleanupErr)
	if result.CleanupErr != nil {
		slog.Error(fmt.Sprintf("Component %s still owns runtime resources: %v", r.id, result.CleanupErr), "plugin_id", r.id, "error", result.CleanupErr)
		return
	}
	if result.StateErr != nil {
		slog.Error(fmt.Sprintf("Failed to record the exit of component %s: %v", r.id, result.StateErr), "plugin_id", r.id, "error", result.StateErr)
	}
	if r.stopping || r.failure != nil {
		return
	}
	if result.RunErr != nil {
		slog.Error(fmt.Sprintf("Component %s exited abnormally: %v", r.id, result.RunErr), "plugin_id", r.id, "state", result.State, "error", result.RunErr)
	} else {
		slog.Info(fmt.Sprintf("Component %s exited with state %s", r.id, result.State), "plugin_id", r.id, "state", result.State)
	}
	c.afterProcessExit(ctx, r.id, result.Abnormal)
}

// settleProcessExit 仅在进程清理成功后归还槽，失败时发布原始清理错误。
func (c *Controller) settleProcessExit(r *runningComponent, cleanupErr error) {
	r.cleanupErr = cleanupErr
	if cleanupErr != nil {
		c.Registry.publish(r)
		return
	}
	c.release(r)
}

// afterProcessExit 应用原异常重启窗口，超过上限时持久化停用。
func (c *Controller) afterProcessExit(ctx context.Context, id string, abnormal bool) {
	enabled, err := c.Registry.store.Component.Enabled(ctx, id)
	if err != nil {
		slog.Error(fmt.Sprintf("Failed to read whether component %s is enabled: %v", id, err), "plugin_id", id, "error", err)
		return
	}
	if !enabled {
		return
	}
	switch c.restart.OnExit(id, abnormal, time.Now()) {
	case host.DecisionRestart:
		if err := c.Start(ctx, id); err != nil {
			slog.Error(fmt.Sprintf("Failed to restart component %s: %v", id, err), "plugin_id", id, "error", err)
		}
	case host.DecisionDisable:
		if err := c.Registry.store.Component.SetEnabled(ctx, id, false); err != nil {
			slog.Error(fmt.Sprintf("Failed to disable component %s: %v", id, err), "plugin_id", id, "error", err)
			return
		}
		c.Bindings.Router.RemoveRouteSnapshot(id)
		slog.Error(fmt.Sprintf("Disabled component %s after %d abnormal exits within %s", id, c.values.RestartMaxCrashes, c.values.RestartWindow), "plugin_id", id, "crashes", c.values.RestartMaxCrashes, "window", c.values.RestartWindow)
	}
}
