// Package pin 定义 `alonabot plugin pin` 命令。
package pin

import (
	"net/http"

	"github.com/AlonaBot/AlonaBot/internal/cli/internal/adminclient"
	"github.com/AlonaBot/AlonaBot/internal/shared/adminapi"
	"github.com/spf13/cobra"
)

// New 构造 plugin pin 命令并绑定参数。
func New(options *adminclient.Options) *cobra.Command {
	command := &cobra.Command{Use: "pin <id> [version]", Short: "Pin or unpin an installed component version", Args: cobra.RangeArgs(1, 2)}
	command.RunE = func(cmd *cobra.Command, args []string) error {
		request := map[string]any{"id": args[0]}
		constraint := ""
		if len(args) > 1 {
			constraint = args[1]
		}
		request["constraint"] = constraint
		return options.Call(cmd, http.MethodPost, adminapi.Prefix+"/packages/pin", request)
	}
	return command
}
