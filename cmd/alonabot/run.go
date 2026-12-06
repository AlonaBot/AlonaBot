package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/AlonaBot/AlonaBot/internal/app"
	"github.com/AlonaBot/AlonaBot/internal/development"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
)

// consoleEnabled 根据显式开关、终端与已配置的 Adapter 实例决定是否装配控制台。
func consoleEnabled(dataDir string, explicit, enabled, terminal bool) (bool, error) {
	if explicit {
		return enabled, nil
	}
	if !terminal {
		return false, nil
	}
	raw, err := os.ReadFile(filepath.Join(dataDir, "core_config.json"))
	if errors.Is(err, os.ErrNotExist) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	var configuration struct {
		Adapters map[string]struct {
			Instances map[string]json.RawMessage `json:"instances"`
		} `json:"adapters"`
	}
	if err := json.Unmarshal(raw, &configuration); err != nil {
		return false, fmt.Errorf("read console adapter settings: %w", err)
	}
	for _, group := range configuration.Adapters {
		if len(group.Instances) != 0 {
			return false, nil
		}
	}
	return true, nil
}

// runDevelopment 用同一信号 context 构建并运行 Core，停机后归还热重载产物再交接重启。
func runDevelopment(parent context.Context, dirs []string, reload bool, interval time.Duration, options app.Options) (err error) {
	ctx, cancel := signal.NotifyContext(parent, os.Interrupt, syscall.SIGTERM)
	defer cancel()

	// 1. 准备启动描述与静态文件系统，再装配可选控制台。
	projects, err := development.Prepare(ctx, dirs, options.DataDir)
	if err != nil {
		if err == context.Canceled {
			return nil
		}
		return err
	}
	defer func() { err = errors.Join(err, projects.Close()) }()
	components, webUIs := projects.Startup()
	options.Components = append(options.Components, components...)
	options.WebUIs = append(options.WebUIs, webUIs...)
	options.RestartSupported = true
	var console *consoleAdapter
	if _, enabled := options.RuntimeAdapters[consoleAdapterID]; enabled {
		console = &consoleAdapter{input: os.Stdin, output: os.Stdout, terminal: isTerminal(os.Stdout), inputTerminal: isTerminal(os.Stdin)}
		options.Components = append(options.Components, development.BuiltinAdapter(console, consoleComponentID))
		options.ConsoleOutput = consoleLogWriter{console, os.Stderr}
	}
	core, err := app.Start(ctx, options)
	if err == context.Canceled {
		return nil
	}
	if err != nil {
		return err
	}
	if console != nil {
		go func() {
			if err := console.readInput(); err != nil {
				console.mu.Lock()
				instance := console.current
				console.mu.Unlock()
				slog.Error("console input failed", "error", err)
				if reportErr := instance.core.ReportFailure(ctx, errcode.Internal.New(err.Error())); reportErr != nil {
					slog.Error("report console failure", "error", reportErr)
				}
			}
		}()
	}

	// 2. 让轮询随 Core 停止，等待它归还产物后才消费进程级重启快照。
	var stopped chan struct{}
	if reload && projects.HasProjects() {
		stopped = make(chan struct{})
		go func() { defer close(stopped); projects.Poll(ctx, core, interval) }()
	}
	err = core.Wait()
	cancel()
	if stopped != nil {
		<-stopped
	}
	restartSpec, shouldRestart, specErr := core.RestartSpec()
	if specErr != nil {
		return errors.Join(err, specErr)
	}
	if err == nil && shouldRestart {
		if err := projects.Close(); err != nil {
			return err
		}
		return app.Reexec(restartSpec)
	}
	return err
}
