// Package unset 定义 `alonabot profile unset` 命令。
package unset

import (
	"encoding/json"

	"github.com/AlonaBot/AlonaBot/internal/cli/internal/adminclient"
	"github.com/AlonaBot/AlonaBot/internal/cli/profile/internal/overrides"
	"github.com/spf13/cobra"
)

// New 构造 profile unset 命令并绑定参数。
func New(options *adminclient.Options) *cobra.Command {
	use, short := "unset <id> <plugin-id> <field-path>", "Remove a profile field override"
	argsSpec := cobra.ExactArgs(3)
	return &cobra.Command{
		Use:   use,
		Short: short,
		Args:  argsSpec,
		RunE: func(cmd *cobra.Command, args []string) error {
			value := json.RawMessage("null")
			return overrides.Edit(cmd, options, args[0], args[1], args[2], value)
		}}
}
