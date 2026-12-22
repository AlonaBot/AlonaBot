// Package cli 装配 alonabot 命令行树、退出码映射及本地管理 API 客户端。
//
// 命令按职责分为三组：Core 根命令（run、status、update、restart、shutdown、logs、diagnose、tune、admin）、
// 管理命名空间（plugin/component、adapter、profile）和顶层开发脚手架命令（init、check、build、test、pack）。
//
// 包的组成：
//   - [Execute] 与 [NewRootCommand] 装配根命令并映射退出码。
//   - managementClient 封装本地管理连接、凭据读取与统一错误处理（adminclient.go）。
//   - 各领域命令分置在 run.go、core_lifecycle.go、logs.go、diagnose.go、admin.go、plugin.go、adapter.go、profile.go 与 dev.go。
package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/AlonaBot/AlonaBot/internal/app"
	"github.com/AlonaBot/AlonaBot/internal/tune"
	"github.com/spf13/cobra"
)

const (
	exitFailure = 1 // 运行失败。
	exitUsage   = 2 // 参数或设置错误。

	groupCore        = "core"
	groupManagement  = "management"
	groupDevelopment = "development"
)

// Build 保存由构建 ldflags 注入的版本与构建日期。
type Build struct {
	Version   string
	BuildDate string
}

// IO 绑定命令执行的标准输入输出；字段为 nil 时默认使用当前进程的标准流。
type IO struct {
	In  io.Reader
	Out io.Writer
	Err io.Writer
}

// exitError 为错误绑定进程退出码，替代跨命令透传退出码指针。
type exitError struct {
	code int
	err  error
}

// Error 返回底层错误文本。
func (e *exitError) Error() string { return e.err.Error() }

// Unwrap 暴露底层错误供 errors.Is 和 errors.As 检查。
func (e *exitError) Unwrap() error { return e.err }

// fail 将运行期错误标记为 exitFailure；err 为 nil 时返回 nil。
func fail(err error) error {
	if err == nil {
		return nil
	}
	var existing *exitError
	if errors.As(err, &existing) {
		return err
	}
	return &exitError{code: exitFailure, err: err}
}

// usage 将参数或用法错误标记为 exitUsage；err 为 nil 时返回 nil。
func usage(err error) error {
	if err == nil {
		return nil
	}
	return &exitError{code: exitUsage, err: err}
}

// reportedError 标记已由 Core Logger 记录的运行错误，避免命令层重复输出。
type reportedError struct{ error }

// Execute 解析参数、运行 alonabot 命令并返回进程退出码。
func Execute(args []string, build Build) int {
	return ExecuteWithIO(args, build, IO{In: os.Stdin, Out: os.Stdout, Err: os.Stderr})
}

// ExecuteWithIO 使用指定标准流执行 alonabot 命令并返回进程退出码。
func ExecuteWithIO(args []string, build Build, streams IO) int {
	if streams.In == nil {
		streams.In = os.Stdin
	}
	if streams.Out == nil {
		streams.Out = os.Stdout
	}
	if streams.Err == nil {
		streams.Err = os.Stderr
	}

	var helpErr error
	root := NewRootCommand(build, streams, &helpErr)
	root.SetArgs(args)
	err := root.Execute()
	if err == nil {
		err = helpErr
	}
	if err != nil {
		var reported *reportedError
		if !errors.As(err, &reported) {
			_, _ = fmt.Fprintln(streams.Err, "alonabot:", err)
		}
		var coded *exitError
		if errors.As(err, &coded) {
			return coded.code
		}
		return exitUsage
	}
	return 0
}

// NewRootCommand 构造完整的 alonabot 根命令树，供主程序与测试复用。
func NewRootCommand(build Build, streams IO, helpErr *error) *cobra.Command {
	// 1. 最先捕获未修改的原始启动环境，再登记根命令与三层帮助分组。
	initialEnviron := os.Environ()
	var inputs []string
	var values tune.Values

	root := &cobra.Command{
		Use:           "alonabot",
		Short:         "Run, manage and develop with AlonaBot Core",
		SilenceErrors: true,
		SilenceUsage:  true,
		Args:          cobra.NoArgs,
		RunE:          func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	if streams.In != nil {
		root.SetIn(streams.In)
	}
	if streams.Out != nil {
		root.SetOut(streams.Out)
	}
	if streams.Err != nil {
		root.SetErr(streams.Err)
	}
	configureVersion(root, build)
	root.CompletionOptions.DisableDefaultCmd = true
	root.AddGroup(
		&cobra.Group{ID: groupCore, Title: "Core Commands:"},
		&cobra.Group{ID: groupManagement, Title: "Management Commands:"},
		&cobra.Group{ID: groupDevelopment, Title: "Development Commands:"},
	)

	root.PersistentFlags().StringArrayVar(&inputs, "args", nil, "tuning overrides (KEY=VALUE,... or a text file; repeatable)")
	root.PersistentPreRunE = func(cmd *cobra.Command, _ []string) error {
		var err error
		overrides := inputs
		if env := os.Getenv("ALONABOT_ARGS"); env != "" {
			overrides = append([]string{env}, overrides...)
		}
		values, _, err = tune.Parse(overrides)
		return err
	}

	// 2. 挂载三层命令：Core 根命令、管理命名空间、顶层开发脚手架及内部重启助手。
	runCmd := newRunCommand(initialEnviron, &inputs, &values)
	root.AddCommand(
		runCmd,
		newStatusCommand(),
		newUpdateCommand(),
		newRestartCommand(),
		newShutdownCommand(),
		newLogsCommand(),
		newDiagnoseCommand(),
		newTuneCommand(&values),
		newAdminCommand(),
	)
	root.AddCommand(
		newPluginCommand(),
		newAdapterCommand(),
		newProfileCommand(),
	)
	root.AddCommand(
		newInitCommand(),
		newCheckCommand(),
		newBuildCommand(),
		newTestCommand(&values),
		newPackCommand(),
	)
	root.AddCommand(newInternalRestartCommand())

	// 3. Cobra 在 PreRun 之前处理 --help，帮助路径也要校验全局调优覆盖。
	help := root.HelpFunc()
	root.SetHelpFunc(func(cmd *cobra.Command, args []string) {
		_, _, parseErr := tune.Parse(inputs)
		if parseErr != nil {
			if helpErr != nil {
				*helpErr = parseErr
			}
			return
		}
		help(cmd, args)
	})
	return root
}

// newTuneCommand 构造查看调优参数表的命令。
func newTuneCommand(values *tune.Values) *cobra.Command {
	tuneCmd := &cobra.Command{
		Use:     "tune",
		Short:   "Inspect Core tuning parameters",
		GroupID: groupCore,
		Args:    cobra.NoArgs,
		RunE:    func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	tuneCmd.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "List default and effective tuning parameters",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return fail(tune.WriteList(cmd.OutOrStdout(), *values))
		},
	})
	return tuneCmd
}

// newInternalRestartCommand 把 Windows 重启助手的继承句柄和快照路径交给 app。
func newInternalRestartCommand() *cobra.Command {
	var parentHandle uint64
	var specPath string
	command := &cobra.Command{
		Use:    "__internal-restart",
		Short:  "Internal helper used to restart Core on Windows",
		Hidden: true,
		Args:   cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			return fail(app.RunWindowsRestartHelper(parentHandle, specPath))
		},
	}
	command.Flags().Uint64Var(&parentHandle, "parent-handle", 0, "inherited parent process handle")
	command.Flags().StringVar(&specPath, "spec", "", "path to serialized restart spec")
	return command
}

// configureVersion 登记版本输出及构建信息格式。
func configureVersion(cmd *cobra.Command, build Build) {
	v := build.Version
	if v == "" {
		v = "dev"
	}
	cmd.Version = strings.TrimPrefix(v, "v")
	format := "{{.Name}} version {{.Version}}"
	if build.BuildDate != "" {
		format += " (" + build.BuildDate + ")"
	}
	format += "\nhttps://github.com/AlonaBot/AlonaBot"
	if cmd.Version != "dev" {
		format += "/releases/tag/v{{.Version}}"
	}
	cmd.SetVersionTemplate(format + "\n")
}
