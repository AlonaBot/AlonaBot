// Package unassign 定义 `alonabot profile unassign` 命令。
package unassign

import (
	"github.com/AlonaBot/AlonaBot/internal/cli/internal/adminclient"
	"github.com/AlonaBot/AlonaBot/internal/cli/profile/internal/overrides"
	"github.com/spf13/cobra"
)

// New 构造 profile unassign 命令并绑定参数。
func New(options *adminclient.Options) *cobra.Command {
	use, short := "unassign <instance-or-sid>", "Remove a profile assignment"
	argsSpec := cobra.ExactArgs(1)
	return &cobra.Command{
		Use:   use,
		Short: short,
		Args:  argsSpec,
		RunE: func(cmd *cobra.Command, args []string) error {
			return overrides.Assign(cmd, options, args[0], nil)
		}}
}
