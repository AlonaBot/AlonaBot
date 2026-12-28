// Package check 定义 `alonabot check` 命令。
package check

import (
	"github.com/AlonaBot/AlonaBot/internal/cli/development"
	"github.com/AlonaBot/AlonaBot/internal/cli/internal/exit"
	"github.com/AlonaBot/AlonaBot/internal/cli/internal/project"
	"github.com/AlonaBot/AlonaBot/internal/core/build/generate"
	"github.com/spf13/cobra"
)

// New 转接组件或库应用的只读校验。
func New() *cobra.Command {
	var options generate.Options
	command := &cobra.Command{
		Use:     "check [directory]",
		Short:   "Check component or library application resources without changing the project",
		GroupID: "development",
		Args:    cobra.MaximumNArgs(1),
	}
	project.Flags(command, &options)
	command.RunE = func(cmd *cobra.Command, args []string) error {
		options.Dir = project.Directory(args)
		return exit.Fail(development.Check(cmd.Context(), options))
	}
	return command
}
