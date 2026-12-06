package runtime

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"time"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/host"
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

// Do 等待队列接纳。接纳后的调用即使取消，也必须等操作交回暂存资源所有权。
func (c *Runtime) Do(ctx context.Context, apply func(context.Context) error) error {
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
		return errors.Join(result.err, c.ApplySleep(ctx))
	}
	return result.err
}

// componentExit 携带触发信号对应的槽和 Session 身份；观察者不修改槽。
type componentExit struct {
	running    *runningComponent
	sessionKey string
}

// observeNewSlots 为每个已交接的资源登记一次退出观察。
func (c *Runtime) observeNewSlots() {
	c.slots.Range(func(_, value any) bool {
		r := value.(*runningComponent)
		if !r.watched {
			r.watched = true
			c.watch(r)
		}
		return true
	})
}

// watch 监听断链或运行端退出；同进程断链后还要交回真实的 SDK 完成信号。
func (c *Runtime) watch(r *runningComponent) {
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
				case <-c.stopping:
				}
			}
		case <-c.stopping:
		}
	})
}

// sendExit 将观察交给运行队列；关机移交后直接退出观察。
func (c *Runtime) sendExit(event componentExit) bool {
	select {
	case c.exits <- event:
		return true
	case <-c.stopping:
		return false
	}
}

// Loop 接手启动期运行槽，直至 Core 取消、生命周期请求或不可恢复的退出。
func (c *Runtime) Loop(ctx context.Context, shutdown <-chan struct{}, httpErrors <-chan error) error {
	ctx, cancelLoop := context.WithCancel(ctx)
	defer cancelLoop()
	c.observeNewSlots()
	ticker := time.NewTicker(c.values.MediaTTL)
	defer ticker.Stop()
	idleTicker := time.NewTicker(IdleCheckInterval)
	defer idleTicker.Stop()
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
		case op := <-c.operations:
			sleep := c.settings.Settings().Sleep
			operationContext, cancel := context.WithCancel(op.ctx)
			stopCancel := context.AfterFunc(ctx, cancel)
			err := op.apply(operationContext)
			stopCancel()
			cancel()
			c.observeNewSlots()
			publishedSleep = c.settings.Settings().Sleep
			op.result <- operationResult{err: err, sleepChanged: !reflect.DeepEqual(sleep, publishedSleep)}
		case <-ticker.C:
			c.media.Sweep()
		case now := <-idleTicker.C:
			if err := c.checkIdle(ctx, now); err != nil {
				slog.Error(fmt.Sprintf("Failed to check idle components: %v", err), "error", err)
			}
		}
	}
}

// handleExit 只裁决当前槽的退出，并在资源归还后应用对应的业务策略。
func (c *Runtime) handleExit(ctx context.Context, event componentExit) error {
	r := event.running
	if c.current(r.id) != r || event.sessionKey != r.caller.SessionKey {
		return nil
	}
	if r.prepared != nil {
		if err := c.stop(r, time.Now(), host.NewStopTiming(c.values), pb.StopReason_STOP_REASON_DISABLE, nil); err != nil {
			slog.Error(fmt.Sprintf("Failed to clear startup resources for component %s: %v", r.id, err), "plugin_id", r.id, "error", err)
		}
		return nil
	}
	if r.process == nil {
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

	result := r.process.ObserveExit()
	r.cleanupErr = result.CleanupErr
	if result.CleanupErr != nil {
		c.publish(r)
		slog.Error(fmt.Sprintf("Component %s still owns runtime resources: %v", r.id, result.CleanupErr), "plugin_id", r.id, "error", result.CleanupErr)
		return nil
	}
	c.release(r)
	if result.StateErr != nil {
		slog.Error(fmt.Sprintf("Failed to record the exit of component %s: %v", r.id, result.StateErr), "plugin_id", r.id, "error", result.StateErr)
	}
	if r.stopping || r.failure != nil {
		return nil
	}
	if result.RunErr != nil {
		slog.Error(fmt.Sprintf("Component %s exited abnormally: %v", r.id, result.RunErr), "plugin_id", r.id, "state", result.State, "error", result.RunErr)
	} else {
		slog.Info(fmt.Sprintf("Component %s exited with state %s", r.id, result.State), "plugin_id", r.id, "state", result.State)
	}
	c.afterProcessExit(ctx, r.id, result.Abnormal)
	return nil
}

// afterProcessExit 应用原异常重启窗口，超过上限时持久化停用。
func (c *Runtime) afterProcessExit(ctx context.Context, id string, abnormal bool) {
	enabled, err := c.store.Enabled(ctx, id)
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
		if err := c.store.SetEnabled(ctx, id, false); err != nil {
			slog.Error(fmt.Sprintf("Failed to disable component %s: %v", id, err), "plugin_id", id, "error", err)
			return
		}
		c.router.RemoveRouteSnapshot(id)
		slog.Error(fmt.Sprintf("Disabled component %s after %d abnormal exits within %s", id, c.values.RestartMaxCrashes, c.values.RestartWindow), "plugin_id", id, "crashes", c.values.RestartMaxCrashes, "window", c.values.RestartWindow)
	}
}
