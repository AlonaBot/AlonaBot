// alonabot 命令运行 Core，构建、检查和打包组件工程，并经管理 HTTP API 操作组件。
// --version 输出构建版本、可选日期与仓库或 Release 地址。
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/app"
	"github.com/AlonaBot/AlonaBot/internal/core/logging"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"
	"github.com/AlonaBot/AlonaBot/internal/tune"
	"github.com/spf13/cobra"
)

const (
	exitFailure = 1 // 运行失败。
	exitUsage   = 2 // 参数或设置错误。
)

// main 用命令执行结果设置进程退出码。
func main() { os.Exit(execute(os.Args[1:])) }

// reportedError 标记已由 Core Logger 记录的运行错误，避免命令层重复输出。
type reportedError struct{ error }

// execute 解析 CLI 参数、执行所选命令并返回退出码。
func execute(args []string) int {
	// 1. 最先捕获未修改的原始启动环境；参数解析失败使用 usage 退出码，进入业务执行后切换为 failure。
	initialEnviron := os.Environ()
	code := exitUsage
	var inputs []string
	var values tune.Values
	root := &cobra.Command{Use: "alonabot", Short: "Run and configure AlonaBot Core", SilenceErrors: true, SilenceUsage: true}
	configureVersion(root)
	root.Args = cobra.ArbitraryArgs
	root.CompletionOptions.DisableDefaultCmd = true
	root.PersistentFlags().StringArrayVar(&inputs, "args", nil, "tuning overrides (KEY=VALUE,... or a text file; repeatable)")
	root.PersistentPreRunE = func(cmd *cobra.Command, args []string) error {
		var err error
		overrides := inputs
		if env := os.Getenv("ALONABOT_ARGS"); env != "" {
			overrides = append([]string{env}, overrides...)
		}
		values, _, err = tune.Parse(overrides)
		return err
	}
	var dataDir, format, listen string
	var reload, stdio, console bool
	levelText := "info"
	runCommand := &cobra.Command{Use: "run [directories...]", Short: "Build development components and run AlonaBot Core", Args: cobra.ArbitraryArgs}
	for _, command := range []*cobra.Command{root, runCommand} {
		flags := command.Flags()
		flags.StringVar(&dataDir, "data-dir", "data", "Core data directory (only one Core per directory)")
		flags.StringVar(&listen, "listen", "", "Core HTTP listen address (overrides settings for this run)")
		flags.StringVar(&levelText, "log-level", "info", "global log level: debug, info, warn, error or critical")
		flags.StringVar(&format, "log-format", string(logging.FormatText), "stderr log format: text or json")
		flags.BoolVar(&reload, "reload", true, "rebuild and restart changed development components")
		flags.BoolVar(&stdio, "stdio", false, "use stdio for all Native component processes in this run")
		flags.BoolVar(&console, "console", false, "chat in this terminal (default: terminal stdin and no configured adapter instances)")
	}
	runCommand.RunE = func(cmd *cobra.Command, args []string) error {
		// 展示默认值由 Cobra 持有，只有显式设置的参数才覆盖 Core 配置。
		flags := cmd.Flags()
		options := app.Options{DataDir: dataDir, Args: inputs, InitialEnviron: initialEnviron, Stdio: stdio}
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
				return fmt.Errorf("--log-level must be debug, info, warn, error or critical")
			}
		}
		if flags.Changed("log-format") {
			options.LogFormat = &format
		}
		enabled, err := consoleEnabled(dataDir, flags.Changed("console"), console, isTerminal(os.Stdin))
		if err != nil {
			return err
		}
		if enabled {
			level := slog.LevelWarn
			options.DefaultStderrLevel = &level
			options.RuntimeAdapters = map[string]settings.AdapterSettings{consoleAdapterID: {
				Package: consoleComponentID, Instances: map[string]json.RawMessage{consoleInstanceID: json.RawMessage(`{}`)},
			}}
			options.RuntimeAdmins = []settings.Admin{{AdapterID: consoleAdapterID, UserID: consoleUserID}}
		}
		code = exitFailure
		if err := runDevelopment(cmd.Context(), args, reload, values.DevReloadPoll, options); err != nil {
			var detail *validate.Error
			if errors.As(err, &detail) && detail.Code == pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT {
				code = exitUsage
			}
			return err
		}
		return nil
	}
	root.RunE = runCommand.RunE
	tuneCommand := &cobra.Command{Use: "tune", Short: "Inspect tuning parameters", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error { return cmd.Help() }}
	listCommand := &cobra.Command{Use: "list", Short: "List default and effective tuning parameters", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			code = exitFailure
			return tune.WriteList(os.Stdout, values)
		}}
	tuneCommand.AddCommand(listCommand)
	root.AddCommand(runCommand, tuneCommand, adminTokenCommand(&code))
	root.AddCommand(initCommand(&code), buildCommand(&code), checkCommand(&code), testCommand(&code, &values), packCommand(&code))
	root.AddCommand(managementCommands(&code)...)
	root.AddCommand(logCommands(&code)...)
	root.AddCommand(diagnoseCommand(&code))
	root.AddCommand(internalRestartCommand(&code))

	// 2. 由 Cobra 生成帮助，错误只在这里打印一次。
	var helpErr error
	help := root.HelpFunc()
	root.SetHelpFunc(func(cmd *cobra.Command, args []string) {
		// Cobra 在 PreRun 之前处理 --help，帮助路径也要校验全局覆盖。
		_, _, helpErr = tune.Parse(inputs)
		if helpErr == nil {
			help(cmd, args)
		}
	})
	root.SetArgs(args)
	err := root.Execute()
	if err == nil {
		err = helpErr
	}
	if err != nil {
		var reported *reportedError
		if !errors.As(err, &reported) {
			fmt.Fprintln(os.Stderr, "alonabot:", err)
		}
		return code
	}
	return 0
}

// internalRestartCommand 把 Windows 重启助手的继承句柄和快照路径交给 app。
func internalRestartCommand(code *int) *cobra.Command {
	var parentHandle uint64
	var specPath string
	command := &cobra.Command{
		Use:    "__internal-restart",
		Short:  "Internal helper used to restart Core on Windows",
		Hidden: true,
		Args:   cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			*code = exitFailure
			return app.RunWindowsRestartHelper(parentHandle, specPath)
		},
	}
	command.Flags().Uint64Var(&parentHandle, "parent-handle", 0, "inherited parent process handle")
	command.Flags().StringVar(&specPath, "spec", "", "path to serialized restart spec")
	return command
}

// 发布构建通过 -ldflags 的 -X main.version 和 -X main.buildDate 注入版本与日期。
var (
	version   = "dev"
	buildDate string
)

// configureVersion 登记版本输出及构建信息格式。
func configureVersion(cmd *cobra.Command) {
	cmd.Version = strings.TrimPrefix(version, "v")
	format := "{{.Name}} version {{.Version}}"
	if buildDate != "" {
		format += " (" + buildDate + ")"
	}
	format += "\nhttps://github.com/AlonaBot/AlonaBot"
	if cmd.Version != "dev" {
		format += "/releases/tag/v{{.Version}}"
	}
	cmd.SetVersionTemplate(format + "\n")
}
