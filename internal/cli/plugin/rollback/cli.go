// Package rollback 定义 `alonabot plugin rollback` 命令。
package rollback

import (
	"net/http"

	"github.com/AlonaBot/AlonaBot/internal/cli/internal/adminclient"
	"github.com/AlonaBot/AlonaBot/internal/shared/adminapi"
	"github.com/spf13/cobra"
)

// New 构造 plugin rollback 命令并绑定参数。
func New(options *adminclient.Options) *cobra.Command {
	command := &cobra.Command{Use: "rollback <id> <generation>", Short: "Roll back an installed component to a previous generation", Args: cobra.ExactArgs(2)}
	var yes bool
	command.Flags().BoolVar(&yes, "yes", false, "confirm the operation and its affected objects")
	var manualMigrationApproved bool
	command.Flags().BoolVar(&manualMigrationApproved, "manual-migration-approved", false, "confirm external data has been backed up for this candidate (disable the component first)")
	command.RunE = func(cmd *cobra.Command, args []string) error {
		request := map[string]any{"id": args[0]}
		if yes {
			request["confirm"] = true
		}
		if manualMigrationApproved {
			request["manual_migration_approved"] = true
		}
		request["generation"] = args[1]
		return options.Call(cmd, http.MethodPost, adminapi.Prefix+"/packages/rollback", request)
	}
	return command
}
