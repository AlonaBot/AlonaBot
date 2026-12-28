// Package assign 定义 `alonabot profile assign` 命令。
package assign

import (
	"github.com/AlonaBot/AlonaBot/internal/cli/internal/adminclient"
	"github.com/AlonaBot/AlonaBot/internal/cli/profile/internal/overrides"
	"github.com/spf13/cobra"
)

// New 构造 profile assign 命令并绑定参数。
func New(options *adminclient.Options) *cobra.Command {
	use, short := "assign <id> <instance-or-sid>", "Assign a profile to an instance or session"
	argsSpec := cobra.ExactArgs(2)
	return &cobra.Command{
		Use:   use,
		Short: short,
		Args:  argsSpec,
		RunE: func(cmd *cobra.Command, args []string) error {
			return overrides.Assign(cmd, options, args[1], &args[0])
		}}
}
