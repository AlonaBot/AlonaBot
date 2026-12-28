// Package set 定义 `alonabot profile set` 命令。
package set

import (
	"encoding/json"
	"errors"

	"github.com/AlonaBot/AlonaBot/internal/cli/internal/adminclient"
	"github.com/AlonaBot/AlonaBot/internal/cli/profile/internal/overrides"
	"github.com/spf13/cobra"
)

// New 构造 profile set 命令并绑定参数。
func New(options *adminclient.Options) *cobra.Command {
	use, short := "set <id> <plugin-id> <field-path> <json-value>", "Set a profile field override"
	argsSpec := cobra.ExactArgs(4)
	return &cobra.Command{
		Use:   use,
		Short: short,
		Args:  argsSpec,
		RunE: func(cmd *cobra.Command, args []string) error {
			value := json.RawMessage(args[3])
			if !json.Valid(value) {
				return errors.New("field value must contain one valid JSON value")
			}
			return overrides.Edit(cmd, options, args[0], args[1], args[2], value)
		}}
}
