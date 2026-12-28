// Package disable 定义 `alonabot plugin disable` 命令。
package disable

import (
	"net/http"

	"github.com/AlonaBot/AlonaBot/internal/cli/internal/adminclient"
	"github.com/AlonaBot/AlonaBot/internal/shared/adminapi"
	"github.com/spf13/cobra"
)

// New 构造 plugin disable 命令并绑定参数。
func New(options *adminclient.Options) *cobra.Command {
	command := &cobra.Command{Use: "disable <id>", Short: "Disable an installed component", Args: cobra.ExactArgs(1)}
	var yes bool
	command.Flags().BoolVar(&yes, "yes", false, "confirm the operation and its affected objects")
	command.RunE = func(cmd *cobra.Command, args []string) error {
		request := map[string]any{"id": args[0]}
		if yes {
			request["confirm"] = true
		}
		return options.Call(cmd, http.MethodPost, adminapi.Prefix+"/packages/disable", request)
	}
	return command
}
