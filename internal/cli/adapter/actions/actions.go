// Package actions 定义 `alonabot adapter actions` 命令。
package actions

import (
	"encoding/json"

	"github.com/AlonaBot/AlonaBot/internal/cli/internal/adminclient"
	"github.com/AlonaBot/AlonaBot/internal/cli/internal/exit"
	"github.com/spf13/cobra"
)

// New 构造 adapter actions 命令并绑定参数。
func New(options *adminclient.Options) *cobra.Command {
	return &cobra.Command{
		Use:   "actions <instance> [operation]",
		Short: "Discover live Adapter operations and schemas",
		Args:  cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := options.Debug()
			if err != nil {
				return err
			}
			name := ""
			if len(args) > 1 {
				name = args[1]
			}
			operations, err := c.Operations(cmd.Context(), args[0], name)
			if err != nil {
				return exit.Fail(err)
			}
			return exit.Fail(json.NewEncoder(cmd.OutOrStdout()).Encode(operations))
		},
	}

}
