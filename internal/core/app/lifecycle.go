package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/AlonaBot/AlonaBot/internal/core/host"
	"github.com/AlonaBot/AlonaBot/internal/core/logging"
)

// startLoop 启动后台采样和运行循环，采样在停止接纳后取消并由 shutdown 等待退出。
func (c *Core) startLoop(ctx context.Context) {
	if c.http != nil && c.telemetry != nil {
		telemetryCtx, cancelTelemetry := context.WithCancel(context.WithoutCancel(ctx))
		go func() {
			<-c.stopping
			cancelTelemetry()
		}()
		c.monitors.Go(func() {
			c.telemetry.Run(telemetryCtx)
		})
	}

	go c.run(ctx)
}

// run 等待组件操作循环退出，合并循环与资源清理的错误后通知所有等待方。
func (c *Core) run(ctx context.Context) {
	if c.handler != nil {
		lifetime, cancel := context.WithCancel(context.WithoutCancel(ctx))
		defer cancel()
		stop := context.AfterFunc(ctx, func() {
			c.handler.drain()
			cancel()
		})
		defer stop()
		ctx = lifetime
	}
	c.err = c.assembly.slots.Loop(ctx, c.lifecycleSignal, c.httpErrors)
	c.err = errors.Join(c.err, c.shutdown())
	close(c.done)
}

// shutdown 停止接纳请求并等待运行槽归还，再释放 Core 的公共资源。
func (c *Core) shutdown() error {
	c.lifecycleMu.Lock()
	close(c.stopping)
	c.lifecycleMu.Unlock()
	if c.handler != nil {
		c.handler.drain()
	}
	if c.cancelRuntime != nil {
		c.cancelRuntime()
	}
	var result, listenerErr error
	if c.http != nil {
		ctx, cancel := context.WithTimeout(context.Background(), c.values.StopTotal)
		result = c.http.Shutdown(ctx)
		cancel()
		listenerErr = c.http.Close()
		result = errors.Join(result, listenerErr)
	}
	c.background.Wait() // stopping 已关闭，先等后台任务归还状态库。
	t0 := time.Now()
	timing := host.NewStopTiming(c.values)
	var pending bool

	// 1. 全部业务和组件共用停机起点，先等待已接纳的事件与观察回调。
	if c.assembly != nil {
		ctx, cancel := context.WithDeadline(context.Background(), t0.Add(timing.Drain))
		if err := c.assembly.router.Close(ctx); err != nil {
			slog.Warn(fmt.Sprintf("Stopped waiting for event handlers to drain: %v", err), "error", err)
		}
		if err := c.assembly.hooks.Close(ctx); err != nil {
			slog.Warn(fmt.Sprintf("Stopped waiting for after-send observers to drain: %v", err), "error", err)
		}
		cancel()
		var stopErr error
		pending, stopErr = c.assembly.slots.StopAll(t0, timing)
		result = errors.Join(result, stopErr)
		c.assembly.scheduler.Close()
	}
	c.monitors.Wait()

	if c.output != nil {
		if err := errors.Join(c.err, result); err != nil {
			if c.embedded && c.err != nil {
				slog.Log(context.Background(), logging.LevelCritical, "Core stopped with an error")
			} else {
				slog.Log(context.Background(), logging.LevelCritical, fmt.Sprintf("Core stopped with an error: %v", err), "err", err)
			}
		} else {
			slog.Info("Core stopped")
		}
	}

	// 2. 只有运行槽和公共资源均归还后才开放原地重启。
	if pending && c.embedded {
		released, err := c.assembly.slots.FinishShutdown()
		result = errors.Join(result, err)
		pending = !released
	}
	if pending {
		go func() {
			released, err := c.assembly.slots.FinishShutdown()
			if err != nil {
				slog.Error(fmt.Sprintf("Failed to finish stopping a component: %v", err), "error", err)
			}
			if released {
				_ = c.close() // Wait 已发布超时，原启动入口仍不得重启。
			}
		}()
		return result
	}
	closeErr := c.close()
	if closeErr == nil && listenerErr == nil {
		c.lifecycleMu.Lock()
		c.locksReleased = true
		c.lifecycleMu.Unlock()
	}
	return errors.Join(result, closeErr)
}

// close 关闭日志与追踪后释放状态库持有的 Core 锁。
func (c *Core) close() error {
	var err error
	if c.assembly != nil {
		err = c.assembly.messages.Replies.Close()
	}
	if c.output != nil {
		err = errors.Join(err, c.output.Close())
	}
	if c.trace != nil {
		if traceErr := c.trace.Close(); traceErr != nil {
			c.output.ReportTraceError(traceErr)
		}
	}
	err = errors.Join(err, c.store.Close())
	if c.httpClient != nil {
		c.httpClient.CloseIdleConnections()
	}
	if c.releaseOwners != nil {
		c.releaseOwners()
	}
	if c.temporary {
		if removeErr := os.RemoveAll(c.dir); removeErr != nil {
			err = errors.Join(err, fmt.Errorf("remove temporary Core data directory: %w", removeErr))
		}
	}
	if err != nil {
		slog.Log(context.Background(), logging.LevelCritical, fmt.Sprintf("Failed to close Core resources: %v", err), "error", err)
	}
	return err
}
