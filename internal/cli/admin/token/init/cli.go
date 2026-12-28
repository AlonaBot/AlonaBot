// Package init 定义 `alonabot admin token init` 命令。
package init

import (
	"errors"

	"github.com/AlonaBot/AlonaBot/internal/cli/admin/internal/credential"
	"github.com/AlonaBot/AlonaBot/internal/cli/internal/exit"
	"github.com/spf13/cobra"
)

// New 构造 admin token init 命令并绑定参数。
func New(dataDir *string) *cobra.Command {
	command := &cobra.Command{
		Use:   "init",
		Short: "init the offline admin token (Core must be stopped)",
		Args:  cobra.NoArgs,
	}
	var ifMissing bool
	command.Flags().BoolVar(&ifMissing, "if-missing", false, "Initialize only if no admin credential exists")
	command.RunE = func(cmd *cobra.Command, _ []string) error {
		if *dataDir == "" {
			return errors.New("--data-dir is required")
		}
		return exit.Fail(credential.Write(cmd.Context(), *dataDir, false, ifMissing, cmd.ErrOrStderr()))
	}
	return command
}
