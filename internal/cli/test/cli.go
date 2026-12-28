// Package test 定义 `alonabot test` 命令。
package test

import (
	"github.com/AlonaBot/AlonaBot/internal/cli/development"
	"github.com/AlonaBot/AlonaBot/internal/cli/internal/exit"
	"github.com/AlonaBot/AlonaBot/internal/cli/internal/project"
	"github.com/AlonaBot/AlonaBot/internal/shared/tune"
	"github.com/spf13/cobra"
)

// New 连接离线组件验证与 Cobra 的输出和退出码。
func New(values *tune.Values) *cobra.Command {
	return &cobra.Command{
		Use:     "test [directory]",
		Short:   "Load, register, activate and stop a component in a temporary offline session",
		GroupID: "development",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return exit.Fail(development.Test(cmd.Context(), project.Directory(args), *values, cmd.OutOrStdout(), cmd.ErrOrStderr()))
		},
	}
}
