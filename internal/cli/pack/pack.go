// Package pack 定义 `alonabot pack` 命令。
package pack

import (
	"fmt"
	"strings"

	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	"github.com/AlonaBot/AlonaBot/internal/cli/internal/exit"
	"github.com/AlonaBot/AlonaBot/internal/cli/internal/project"
	"github.com/AlonaBot/AlonaBot/internal/core/build/generate"
	"github.com/AlonaBot/AlonaBot/internal/core/build/pluginkit"
	"github.com/spf13/cobra"
)

// New 构造构建并打包组件的命令。
func New() *cobra.Command {
	var options generate.Options
	var out string
	var targets []string
	command := &cobra.Command{
		Use:     "pack [directory]",
		Short:   "Build component archives for target platforms",
		GroupID: "development",
		Args:    cobra.MaximumNArgs(1),
	}
	flags := command.Flags()
	flags.StringArrayVar(&targets, "target", nil, "target OS/arch (repeatable; default: host platform)")
	flags.StringSliceVar(&options.Tags, "tags", nil, "comma-separated build tags")
	flags.StringVar(&out, "out", "", "output directory (default: <project>/bin)")

	command.RunE = func(cmd *cobra.Command, args []string) error {
		// 1. 将目标参数转换为受支持的发行平台，交给打包器。
		options.Dir = project.Directory(args)
		var platforms []manifest.Platform
		for _, target := range targets {
			goos, goarch, ok := strings.Cut(target, "/")
			if !ok || !manifest.SupportedPlatform(goos, goarch) {
				return exit.Fail(fmt.Errorf("unsupported target %q; supported targets: %v", target, manifest.Platforms))
			}
			platforms = append(platforms, manifest.Platform{OS: goos, Arch: goarch})
		}

		// 2. 打包完成后逐条输出归档路径。
		paths, err := pluginkit.PackTargets(cmd.Context(), options, platforms, out)
		if err != nil {
			return exit.Fail(err)
		}

		for _, path := range paths {
			if _, err := fmt.Fprintln(cmd.OutOrStdout(), "Packed", path); err != nil {
				return exit.Fail(err)
			}
		}
		return nil
	}
	return command
}
