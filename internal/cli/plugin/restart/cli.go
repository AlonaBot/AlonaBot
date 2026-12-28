// Package restart 定义 `alonabot plugin restart` 命令。
package restart

import (
	"net/http"

	"github.com/AlonaBot/AlonaBot/internal/cli/internal/adminclient"
	"github.com/AlonaBot/AlonaBot/internal/shared/adminapi"
	"github.com/spf13/cobra"
)

// New 构造 plugin restart 命令并绑定参数。
func New(options *adminclient.Options) *cobra.Command {
	command := &cobra.Command{Use: "restart <id>", Short: "Restart an installed component process", Args: cobra.ExactArgs(1)}
	command.RunE = func(cmd *cobra.Command, args []string) error {
		request := map[string]any{"id": args[0]}
		return options.Call(cmd, http.MethodPost, adminapi.Prefix+"/packages/restart", request)
	}
	return command
}
