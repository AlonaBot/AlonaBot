// Package uninstall 定义 `alonabot plugin uninstall` 命令。
package uninstall

import (
	"net/http"

	"github.com/AlonaBot/AlonaBot/internal/cli/internal/adminclient"
	components "github.com/AlonaBot/AlonaBot/internal/core/component"
	"github.com/AlonaBot/AlonaBot/internal/shared/httpapi"
	"github.com/spf13/cobra"
)

// New 构造 plugin uninstall 命令并绑定参数。
func New(options *adminclient.Options) *cobra.Command {
	command := &cobra.Command{Use: "uninstall <id>", Short: "Uninstall an installed component", Args: cobra.ExactArgs(1)}
	var yes bool
	command.Flags().BoolVar(&yes, "yes", false, "confirm the operation and its affected objects")
	var purgeData, purgeAll bool
	command.Flags().BoolVar(&purgeData, "purge-data", false, "also delete managed data")
	command.Flags().BoolVar(&purgeAll, "purge", false, "also delete managed data, configuration and installation binding")
	command.MarkFlagsMutuallyExclusive("purge-data", "purge")
	command.RunE = func(cmd *cobra.Command, args []string) error {
		request := map[string]any{"id": args[0]}
		if yes {
			request["confirm"] = true
		}
		purge := components.PurgeNone
		if purgeData {
			purge = components.PurgeData
		}
		if purgeAll {
			purge = components.PurgeAll
		}
		request["purge"] = purge
		return options.Call(cmd, http.MethodPost, httpapi.Prefix+"/packages/uninstall", request)
	}
	return command
}
