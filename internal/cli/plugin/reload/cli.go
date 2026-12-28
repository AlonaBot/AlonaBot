// Package reload 定义 `alonabot plugin reload` 命令。
package reload

import (
	"net/http"

	"github.com/AlonaBot/AlonaBot/internal/cli/internal/adminclient"
	"github.com/AlonaBot/AlonaBot/internal/shared/adminapi"
	"github.com/spf13/cobra"
)

// New 构造 plugin reload 命令并绑定参数。
func New(options *adminclient.Options) *cobra.Command {
	command := &cobra.Command{Use: "reload <id>", Short: "Apply pending configuration changes to an installed component", Args: cobra.ExactArgs(1)}
	var manualMigrationApproved bool
	command.Flags().BoolVar(&manualMigrationApproved, "manual-migration-approved", false, "confirm external data has been backed up for this candidate (disable the component first)")
	command.RunE = func(cmd *cobra.Command, args []string) error {
		request := map[string]any{"id": args[0]}
		if manualMigrationApproved {
			request["manual_migration_approved"] = true
		}
		return options.Call(cmd, http.MethodPost, adminapi.Prefix+"/packages/reload", request)
	}
	return command
}
