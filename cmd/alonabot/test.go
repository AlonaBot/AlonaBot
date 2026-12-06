package main

import (
	"github.com/AlonaBot/AlonaBot/internal/development"
	"github.com/AlonaBot/AlonaBot/internal/tune"
	"github.com/spf13/cobra"
)

// testCommand 连接离线组件验证与 Cobra 的输出和退出码。
func testCommand(code *int, values *tune.Values) *cobra.Command {
	command := &cobra.Command{Use: "test [directory]", Short: "Load, register, activate and stop a component in a temporary offline session", Args: cobra.MaximumNArgs(1)}
	command.RunE = func(cmd *cobra.Command, args []string) error {
		*code = exitFailure
		return development.Test(cmd.Context(), componentDirectory(args), *values, cmd.OutOrStdout(), cmd.ErrOrStderr())
	}
	return command
}
