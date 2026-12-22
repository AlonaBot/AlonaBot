package cli

import (
	"fmt"
	"strings"

	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	"github.com/AlonaBot/AlonaBot/internal/app"
	"github.com/AlonaBot/AlonaBot/internal/development"
	"github.com/AlonaBot/AlonaBot/internal/generate"
	"github.com/AlonaBot/AlonaBot/internal/pluginkit"
	"github.com/AlonaBot/AlonaBot/internal/tune"
	"github.com/spf13/cobra"
)

// newInitCommand 构造创建组件工程的开发脚手架命令。
func newInitCommand() *cobra.Command {
	var id, role, adapterID, module string
	command := &cobra.Command{
		Use:     "init [directory]",
		Short:   "Create a component project in an empty directory",
		GroupID: groupDevelopment,
		Args:    cobra.MaximumNArgs(1),
	}
	flags := command.Flags()
	flags.StringVar(&id, "id", "", "component ID (default: directory name)")
	flags.StringVar(&role, "role", string(manifest.RolePlugin), "component role: plugin, adapter, agent or webui")
	flags.StringVar(&adapterID, "adapter-id", "", "platform ID (default: component ID for adapters)")
	flags.StringVar(&module, "module", "", "Go module path (default: directory name outside an existing module)")
	command.RunE = func(cmd *cobra.Command, args []string) error {
		dir := componentDirectory(args)
		needsSDK, err := pluginkit.Init(cmd.Context(), dir, id, manifest.Role(role), adapterID, module, app.Version())
		if err != nil {
			return fail(err)
		}
		if needsSDK {
			if _, err := fmt.Fprintln(cmd.OutOrStdout(), "Development CLI: run go get github.com/AlonaBot/AlonaBot@<version> to select an SDK version."); err != nil {
				return fail(err)
			}
		}
		_, err = fmt.Fprintln(cmd.OutOrStdout(), "Created component project. Change source in plugin.yaml before publishing.")
		return fail(err)
	}
	return command
}

// newCheckCommand 转接组件或库应用的只读校验。
func newCheckCommand() *cobra.Command {
	var options generate.Options
	command := &cobra.Command{
		Use:     "check [directory]",
		Short:   "Check component or library application resources without changing the project",
		GroupID: groupDevelopment,
		Args:    cobra.MaximumNArgs(1),
	}
	componentFlags(command, &options)
	command.RunE = func(cmd *cobra.Command, args []string) error {
		options.Dir = componentDirectory(args)
		return fail(development.Check(cmd.Context(), options))
	}
	return command
}

// newBuildCommand 构建组件或库应用并显示产物路径。
func newBuildCommand() *cobra.Command {
	var options generate.Options
	var out string
	command := &cobra.Command{
		Use:     "build [directory]",
		Short:   "Build a component or library application",
		GroupID: groupDevelopment,
		Args:    cobra.MaximumNArgs(1),
	}
	componentFlags(command, &options)
	command.Flags().StringVar(&out, "out", "", "output directory (default: <project>/bin)")
	command.RunE = func(cmd *cobra.Command, args []string) error {
		options.Dir = componentDirectory(args)
		build, err := development.Build(cmd.Context(), options, out)
		if err != nil {
			return fail(err)
		}
		if build.ID == "" {
			_, err := fmt.Fprintf(cmd.OutOrStdout(), "Built application: %s\n", build.Executable)
			return fail(err)
		}
		_, err = fmt.Fprintf(cmd.OutOrStdout(), "Built %s (%s): %s\n", build.ID, build.Role, build.Executable)
		return fail(err)
	}
	return command
}

// newTestCommand 连接离线组件验证与 Cobra 的输出和退出码。
func newTestCommand(values *tune.Values) *cobra.Command {
	return &cobra.Command{
		Use:     "test [directory]",
		Short:   "Load, register, activate and stop a component in a temporary offline session",
		GroupID: groupDevelopment,
		Args:    cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return fail(development.Test(cmd.Context(), componentDirectory(args), *values, cmd.OutOrStdout(), cmd.ErrOrStderr()))
		},
	}
}

// newPackCommand 构造构建并打包组件的命令。
func newPackCommand() *cobra.Command {
	var options generate.Options
	var out string
	var targets []string
	command := &cobra.Command{
		Use:     "pack [directory]",
		Short:   "Build component archives for target platforms",
		GroupID: groupDevelopment,
		Args:    cobra.MaximumNArgs(1),
	}
	flags := command.Flags()
	flags.StringArrayVar(&targets, "target", nil, "target OS/arch (repeatable; default: host platform)")
	flags.StringSliceVar(&options.Tags, "tags", nil, "comma-separated build tags")
	flags.StringVar(&out, "out", "", "output directory (default: <project>/bin)")

	command.RunE = func(cmd *cobra.Command, args []string) error {
		// 1. 将目标参数转换为受支持的发行平台，交给打包器。
		options.Dir = componentDirectory(args)
		var platforms []manifest.Platform
		for _, target := range targets {
			goos, goarch, ok := strings.Cut(target, "/")
			if !ok || !manifest.SupportedPlatform(goos, goarch) {
				return fail(fmt.Errorf("unsupported target %q; supported targets: %v", target, manifest.Platforms))
			}
			platforms = append(platforms, manifest.Platform{OS: goos, Arch: goarch})
		}

		// 2. 打包完成后逐条输出归档路径。
		paths, err := pluginkit.PackTargets(cmd.Context(), options, platforms, out)
		if err != nil {
			return fail(err)
		}

		for _, path := range paths {
			if _, err := fmt.Fprintln(cmd.OutOrStdout(), "Packed", path); err != nil {
				return fail(err)
			}
		}
		return nil
	}
	return command
}

// componentFlags 将通用 Go 构建参数绑定到命令。
func componentFlags(command *cobra.Command, options *generate.Options) {
	flags := command.Flags()
	flags.StringVar(&options.GOOS, "goos", "", "target operating system (default: Go environment)")
	flags.StringVar(&options.GOARCH, "goarch", "", "target architecture (default: Go environment)")
	flags.StringSliceVar(&options.Tags, "tags", nil, "comma-separated build tags")
}

// componentDirectory 返回参数指定的组件目录，省略时使用当前目录。
func componentDirectory(args []string) string {
	if len(args) == 0 {
		return "."
	}
	return args[0]
}
