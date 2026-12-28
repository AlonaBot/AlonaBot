// Package reset 定义 `alonabot admin token reset` 命令。
package reset

import (
	"errors"

	"github.com/AlonaBot/AlonaBot/internal/cli/admin/internal/credential"
	"github.com/AlonaBot/AlonaBot/internal/cli/internal/exit"
	"github.com/spf13/cobra"
)

// New 构造 admin token reset 命令并绑定参数。
func New(dataDir *string) *cobra.Command {
	command := &cobra.Command{
		Use:   "reset",
		Short: "reset the offline admin token (Core must be stopped)",
		Args:  cobra.NoArgs,
	}
	command.RunE = func(cmd *cobra.Command, _ []string) error {
		if *dataDir == "" {
			return errors.New("--data-dir is required")
		}
		return exit.Fail(credential.Write(cmd.Context(), *dataDir, true, false, cmd.ErrOrStderr()))
	}
	return command
}
