// Package build 定义 `alonabot build` 命令。
package build

import (
	"fmt"

	"github.com/AlonaBot/AlonaBot/internal/cli/development"
	"github.com/AlonaBot/AlonaBot/internal/cli/internal/exit"
	"github.com/AlonaBot/AlonaBot/internal/cli/internal/project"
	"github.com/AlonaBot/AlonaBot/internal/core/build/generate"
	"github.com/spf13/cobra"
)

// New 构建组件或库应用并显示产物路径。
func New() *cobra.Command {
	var options generate.Options
	var out string
	command := &cobra.Command{
		Use:     "build [directory]",
		Short:   "Build a component or library application",
		GroupID: "development",
		Args:    cobra.MaximumNArgs(1),
	}
	project.Flags(command, &options)
	command.Flags().StringVar(&out, "out", "", "output directory (default: <project>/bin)")
	command.RunE = func(cmd *cobra.Command, args []string) error {
		options.Dir = project.Directory(args)
		build, err := development.Build(cmd.Context(), options, out)
		if err != nil {
			return exit.Fail(err)
		}
		if build.ID == "" {
			_, err := fmt.Fprintf(cmd.OutOrStdout(), "Built application: %s\n", build.Executable)
			return exit.Fail(err)
		}
		_, err = fmt.Fprintf(cmd.OutOrStdout(), "Built %s (%s): %s\n", build.ID, build.Role, build.Executable)
		return exit.Fail(err)
	}
	return command
}
