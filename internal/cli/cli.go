// Package cli 装配命令树、全局参数与退出码。
package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/AlonaBot/AlonaBot/internal/cli/adapter"
	"github.com/AlonaBot/AlonaBot/internal/cli/admin"
	building "github.com/AlonaBot/AlonaBot/internal/cli/build"
	"github.com/AlonaBot/AlonaBot/internal/cli/check"
	"github.com/AlonaBot/AlonaBot/internal/cli/diagnose"
	initialize "github.com/AlonaBot/AlonaBot/internal/cli/init"
	"github.com/AlonaBot/AlonaBot/internal/cli/internal/exit"
	"github.com/AlonaBot/AlonaBot/internal/cli/internalrestart"
	"github.com/AlonaBot/AlonaBot/internal/cli/logs"
	"github.com/AlonaBot/AlonaBot/internal/cli/pack"
	"github.com/AlonaBot/AlonaBot/internal/cli/plugin"
	"github.com/AlonaBot/AlonaBot/internal/cli/profile"
	"github.com/AlonaBot/AlonaBot/internal/cli/restart"
	"github.com/AlonaBot/AlonaBot/internal/cli/run"
	"github.com/AlonaBot/AlonaBot/internal/cli/shutdown"
	"github.com/AlonaBot/AlonaBot/internal/cli/status"
	"github.com/AlonaBot/AlonaBot/internal/cli/test"
	tuning "github.com/AlonaBot/AlonaBot/internal/cli/tune"
	"github.com/AlonaBot/AlonaBot/internal/cli/update"
	"github.com/AlonaBot/AlonaBot/internal/shared/tune"
	"github.com/spf13/cobra"
)

const (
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
		_, _ = fmt.Fprintln(streams.Err, "alonabot:", err)
		var coded *exit.Error
		if errors.As(err, &coded) {
			return coded.Code
		}
		return exit.UsageCode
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
	runCmd := run.New(initialEnviron, &inputs, &values)
	root.AddCommand(
		runCmd,
		status.New(),
		update.New(),
		restart.New(),
		shutdown.New(),
		logs.New(),
		diagnose.New(),
		tuning.New(&values),
		admin.New(),
	)
	root.AddCommand(
		plugin.New(),
		adapter.New(),
		profile.New(),
	)
	root.AddCommand(
		initialize.New(),
		check.New(),
		building.New(),
		test.New(&values),
		pack.New(),
	)
	root.AddCommand(internalrestart.New())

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
