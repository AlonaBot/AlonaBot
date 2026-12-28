// Package update 定义 `alonabot plugin update` 命令。
package update

import (
	"net/http"

	"github.com/AlonaBot/AlonaBot/internal/cli/internal/adminclient"
	"github.com/AlonaBot/AlonaBot/internal/cli/plugin/internal/sourceflags"
	"github.com/AlonaBot/AlonaBot/internal/shared/adminapi"
	"github.com/spf13/cobra"
)

// New 构造 plugin update 命令并绑定参数。
func New(options *adminclient.Options) *cobra.Command {
	command := &cobra.Command{Use: "update <id>", Short: "Update an installed component", Args: cobra.ExactArgs(1)}
	var yes bool
	command.Flags().BoolVar(&yes, "yes", false, "confirm the operation and its affected objects")
	var source, archive string
	sourceflags.Bind(command)
	command.Flags().StringVar(&source, "source", "", "GitHub repository owner/repo")
	command.Flags().StringVar(&archive, "archive", "", "local package archive")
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
		candidate, err := sourceflags.Request(archive, source)
		if err != nil {
			return err
		}
		candidate.Confirm = yes
		sourceflags.Apply(cmd, &candidate)
		request["install"] = candidate
		return options.Call(cmd, http.MethodPost, adminapi.Prefix+"/packages/update", request)
	}
	return command
}
