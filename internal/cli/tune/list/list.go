// Package list 定义 `alonabot tune list` 命令。
package list

import (
	"github.com/AlonaBot/AlonaBot/internal/cli/internal/exit"
	"github.com/AlonaBot/AlonaBot/internal/shared/tune"
	"github.com/spf13/cobra"
)

// New 构造 tune list 命令并绑定参数。
func New(values *tune.Values) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List default and effective tuning parameters",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return exit.Fail(tune.WriteList(cmd.OutOrStdout(), *values))
		},
	}

}
