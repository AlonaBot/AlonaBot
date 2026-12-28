// Package internalrestart 定义 `alonabot __internal-restart` 命令。
package internalrestart

import (
	"github.com/AlonaBot/AlonaBot/internal/cli/internal/exit"
	"github.com/AlonaBot/AlonaBot/internal/core/app"
	"github.com/spf13/cobra"
)

// New 把 Windows 重启助手的继承句柄和快照路径交给 app。
func New() *cobra.Command {
	var parentHandle uint64
	var specPath string
	command := &cobra.Command{
		Use:    "__internal-restart",
		Short:  "Internal helper used to restart Core on Windows",
		Hidden: true,
		Args:   cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			return exit.Fail(app.RunWindowsRestartHelper(parentHandle, specPath))
		},
	}
	command.Flags().Uint64Var(&parentHandle, "parent-handle", 0, "inherited parent process handle")
	command.Flags().StringVar(&specPath, "spec", "", "path to serialized restart spec")
	return command
}
