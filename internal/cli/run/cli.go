// Package run 定义 `alonabot run` 命令。
package run

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/cli/console"
	"github.com/AlonaBot/AlonaBot/internal/cli/development"
	"github.com/AlonaBot/AlonaBot/internal/cli/internal/exit"
	"github.com/AlonaBot/AlonaBot/internal/core/app"
	"github.com/AlonaBot/AlonaBot/internal/core/logging"
	"github.com/AlonaBot/AlonaBot/internal/shared/tune"
	"github.com/spf13/cobra"
)

// New 构造启动 Core 与开发热重载的 run 子命令。
func New(initialEnviron []string, inputs *[]string, values *tune.Values) *cobra.Command {
	var dataDir, format, listen string
	var reload, stdio, useConsole bool
	levelText := "info"

	runCmd := &cobra.Command{
		Use:     "run [directories...]",
		Short:   "Build development components and run AlonaBot Core",
		GroupID: "core",
		Args:    cobra.ArbitraryArgs,
	}
	flags := runCmd.Flags()
	flags.StringVar(&dataDir, "data-dir", "data", "Core data directory (only one Core per directory)")
	flags.StringVar(&listen, "listen", "", "Core HTTP listen address (overrides settings for this run)")
	flags.StringVar(&levelText, "log-level", "info", "global log level: debug, info, warn, error or critical")
	flags.StringVar(&format, "log-format", string(logging.FormatText), "stderr log format: text or json")
	flags.BoolVar(&reload, "reload", true, "rebuild and restart changed development components")
	flags.BoolVar(&stdio, "stdio", false, "use stdio for all Native component processes in this run")
	flags.BoolVar(&useConsole, "console", false, "chat in this terminal (default: terminal stdin and no configured adapter instances)")

	runCmd.RunE = func(cmd *cobra.Command, args []string) error {
		// 展示默认值由 Cobra 持有，只有显式设置的参数才覆盖 Core 配置。
		flags := cmd.Flags()
		options := app.Options{DataDir: dataDir, Args: *inputs, InitialEnviron: initialEnviron, Stdio: stdio}
		if flags.Changed("listen") {
			options.Listen = &listen
		}
		if flags.Changed("log-level") {
			level := logging.LevelCritical
			if !strings.EqualFold(levelText, "critical") {
				if err := level.UnmarshalText([]byte(levelText)); err != nil {
					return err
				}
			}
			switch level {
			case slog.LevelDebug, slog.LevelInfo, slog.LevelWarn, slog.LevelError, logging.LevelCritical:
				options.LogLevel = &level
			default:
				return errors.New("--log-level must be debug, info, warn, error or critical")
			}
		}
		if flags.Changed("log-format") {
			options.LogFormat = &format
		}
		enabled, err := consoleEnabled(dataDir, flags.Changed("console"), useConsole, console.IsTerminal(os.Stdin))
		if err != nil {
			return err
		}
		if err := runDevelopment(cmd.Context(), args, reload, values.DevReloadPoll, options, enabled); err != nil {
			var detail *validate.Error
			if errors.As(err, &detail) && detail.Code == pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT {
				return exit.Usage(err)
			}
			return exit.Fail(err)
		}
		return nil
	}
	return runCmd
}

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
func runDevelopment(parent context.Context, dirs []string, reload bool, interval time.Duration, options app.Options, useConsole bool) (err error) {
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
	var startConsole func(context.Context, *app.Core)
	if useConsole {
		startConsole = console.Configure(&options)
	}
	core, err := app.Start(ctx, options)
	if err == context.Canceled {
		return nil
	}
	if err != nil {
		return err
	}
	if startConsole != nil {
		startConsole(ctx, core)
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
