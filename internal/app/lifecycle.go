package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/AlonaBot/AlonaBot/internal/core/host"
	"github.com/AlonaBot/AlonaBot/internal/core/logging"
	"github.com/AlonaBot/AlonaBot/internal/core/manage"
	"github.com/AlonaBot/AlonaBot/internal/core/runtime"
)

// LifecycleAction 标识管理端向 Core 主循环发出的进程级生命周期动作。
type LifecycleAction int

const (
	// LifecycleNone 表示未收到进程级重启或停机请求。
	LifecycleNone LifecycleAction = iota
	// LifecycleRestart 表示优雅停机并释放全部锁后，以原启动环境重新启动 Core。
	LifecycleRestart
	// LifecycleShutdown 表示优雅停机并退出 Core 进程。
	LifecycleShutdown
)

// RestartSpec 描述优雅停机并释放全部锁后原地接管重启所需的执行参数。
type RestartSpec struct {
	Executable string   `json:"executable"`
	Args       []string `json:"args"`     // 保留原 argv，包括 argv[0]。
	Environ    []string `json:"environ"`  // 代理环境变量改写前的进程环境。
	DataDir    string   `json:"data_dir"` // Windows 重启助手据此等待 core.lock 释放。
}

// ExecutablePath 返回启动极早期解析并锁定的 Core 可执行文件绝对路径。
func (c *Core) ExecutablePath() string { return c.executablePath }

// DevelopmentMode 报告本次 Core 是否以开发组件或开发 WebUI 模式启动。
func (c *Core) DevelopmentMode() bool { return c.developmentMode }

// CanRestart 报告当前启动入口是否接入了 RestartSpec 接管闭环且解析到可执行文件路径。
func (c *Core) CanRestart() bool { return c.restartSupported && c.executablePath != "" }

// ListenAddr 返回本次 Core 实际监听的 HTTP 地址；未开启 HTTP 监听时返回空串。
func (c *Core) ListenAddr() string {
	if c.http == nil {
		return ""
	}
	return c.http.Addr
}

// ActiveComponentCount 返回当前已激活组件数，exclude 中的内置组件不计入。
func (c *Core) ActiveComponentCount(exclude ...string) int {
	if c.assembly == nil || c.assembly.runtime == nil {
		return 0
	}
	return c.assembly.runtime.ActiveCount(exclude...)
}

// StderrLevel 返回当前 stderr 文本日志生效的最低级别。
func (c *Core) StderrLevel() slog.Level {
	if c.stderrLevel != nil {
		return *c.stderrLevel
	}
	if c.logLevel != nil {
		return *c.logLevel
	}
	return c.output.Levels().Global()
}

// RequestRestart 向主循环投递优雅重启信号，不经过 c.management.Wait 阻塞链。
func (c *Core) RequestRestart() error {
	if !c.CanRestart() {
		return errors.New("Core restart is not supported by the current host entry point")
	}
	return c.requestLifecycleAction(LifecycleRestart)
}

// RequestShutdown 向主循环投递优雅停机信号。
func (c *Core) RequestShutdown() error {
	return c.requestLifecycleAction(LifecycleShutdown)
}

// requestLifecycleAction 接纳首个进程动作并唤醒运行循环。停机已开始或动作已接纳时返回错误，保留原动作。
func (c *Core) requestLifecycleAction(action LifecycleAction) error {
	c.lifecycleMu.Lock()
	defer c.lifecycleMu.Unlock()
	// 与 shutdown 关闭 stopping 共用锁，使动作接纳和停机开始只有一个先后顺序。
	select {
	case <-c.stopping:
		return errors.New("Core is already stopping")
	default:
	}
	if c.lifecycleAction != LifecycleNone {
		return errors.New("Core lifecycle action is already scheduled")
	}
	c.lifecycleAction = action
	// 只有首次接纳的动作占用容量为 1 的通道，投递无需等待主循环或管理任务排空。
	c.lifecycleSignal <- struct{}{}
	return nil
}

// RestartSpec 在 Core.Wait 返回后报告是否请求了原地重启，并返回执行接管所需的快照参数。
// 若存在延迟持锁或关闭失败，返回非 nil 错误，调用方必须放弃重启并以非 0 退出。
func (c *Core) RestartSpec() (RestartSpec, bool, error) {
	<-c.done
	c.lifecycleMu.Lock()
	action := c.lifecycleAction
	locksReleased := c.locksReleased
	c.lifecycleMu.Unlock()

	if action != LifecycleRestart {
		return RestartSpec{}, false, nil
	}
	if !locksReleased {
		return RestartSpec{}, false, errors.New("Core shutdown did not release all locks; refusing to restart")
	}
	if c.executablePath == "" {
		return RestartSpec{}, false, errors.New("Core executable path is empty; refusing to restart")
	}
	return RestartSpec{
		Executable: c.executablePath,
		Args:       slices.Clone(os.Args),
		Environ:    slices.Clone(c.initialEnviron),
		DataDir:    c.dir,
	}, true, nil
}

// resolveExecutablePath 在启动早期解析当前进程可执行文件路径并展开符号链接，
// 防止 Linux 上二进制改名后 os.Executable 跟随 inode 指向 .bak 路径。
func resolveExecutablePath() string {
	executable, err := os.Executable()
	if err != nil || executable == "" {
		return ""
	}
	if resolved, evalErr := filepath.EvalSymlinks(executable); evalErr == nil && resolved != "" {
		return resolved
	}
	if abs, absErr := filepath.Abs(executable); absErr == nil && abs != "" {
		return abs
	}
	return executable
}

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

// Wait 等待 Core 停止；组件停止超时或开发组件异常退出时返回含组件 ID 的错误。
func (c *Core) Wait() error { <-c.done; return c.err }

// run 等待 runtime 交还队列，再发布 Core 的停机结果。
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
	c.err = c.assembly.runtime.Loop(ctx, c.lifecycleSignal, c.httpErrors)
	c.err = errors.Join(c.err, c.shutdown())
	close(c.done)
}

// RestartDevelopment 用当前描述重启，或在身份、依赖核对后原子切换到已构建的描述。
func (c *Core) RestartDevelopment(ctx context.Context, id string, replacement *runtime.Development) error {
	return c.assembly.runtime.Do(ctx, func(ctx context.Context) error {
		entry, ok := c.assembly.runtime.Development(id)
		if !ok {
			return fmt.Errorf("component %s is not a development component", id)
		}
		if replacement != nil {
			next := replacement.Manifest
			if next.ID != id || next.Role != entry.Manifest.Role || next.AdapterID != entry.Manifest.AdapterID {
				return fmt.Errorf("development component identity changed: %s", id)
			}
			entry = *replacement
			entry.Stdio = c.stdio
		}
		// 运行依赖通过后，才允许 runtime 停止旧 Session。
		installed, err := manage.InstalledDependencies(ctx, c.store.Component, c.assembly.runtime.Descriptor)
		if err != nil {
			return err
		}
		if err := manage.CheckDependencies(entry.Manifest, installed); err != nil {
			return err
		}
		return c.assembly.runtime.Restart(ctx, entry)
	})
}

// RestartInstance 只重新准备并启动开发 Adapter 的指定实例。
func (c *Core) RestartInstance(ctx context.Context, adapterID, instanceID string) error {
	return c.assembly.runtime.Do(ctx, func(ctx context.Context) error {
		id, ok := c.developmentAdapters[adapterID]
		if !ok {
			return fmt.Errorf("adapter %s is not a development component", adapterID)
		}
		if err := c.reloadSettings(); err != nil {
			return err
		}
		return c.assembly.runtime.RestartInstance(ctx, id, instanceID)
	})
}

// shutdown 停止管理接纳并等待运行槽归还，再释放 Core 的公共资源。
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
	if c.management != nil {
		c.management.Wait() // stopping 已关闭，任务随之取消。
	}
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
		pending, stopErr = c.assembly.runtime.StopAll(t0, timing)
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

	// 2. 只有运行槽和公共资源均交回后才开放原地重启。
	if pending && c.embedded {
		released, err := c.assembly.runtime.FinishShutdown()
		result = errors.Join(result, err)
		pending = !released
	}
	if pending {
		go func() {
			released, err := c.assembly.runtime.FinishShutdown()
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
		err = errors.Join(c.assembly.messages.Close(), c.assembly.archive.Close())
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
