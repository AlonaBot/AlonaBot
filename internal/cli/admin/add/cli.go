// Package add 定义 `alonabot admin add` 命令。
package add

import (
	"net/http"

	"github.com/AlonaBot/AlonaBot/internal/cli/internal/adminclient"
	"github.com/AlonaBot/AlonaBot/internal/shared/adminapi"
	"github.com/spf13/cobra"
)

// New 构造 admin add 命令并绑定参数。
func New(options *adminclient.Options) *cobra.Command {
	command := &cobra.Command{
		Use:   "add <adapter_id>:<external_user_id>",
		Short: "Update Core administrators",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return options.Call(cmd, http.MethodPost, adminapi.Prefix+"/admins/add", struct {
				User string `json:"user"`
			}{args[0]})
		},
	}
	command.Flags().StringVar(&options.AdminURL, "admin-url", "", "Local Core connection URL (default: listen in core_config.json)")
	return command
}
