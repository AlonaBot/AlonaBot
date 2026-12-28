// Package create 定义 `alonabot profile create` 命令。
package create

import (
	"net/http"

	"github.com/AlonaBot/AlonaBot/internal/cli/internal/adminclient"
	"github.com/AlonaBot/AlonaBot/internal/shared/adminapi"
	"github.com/spf13/cobra"
)

// New 构造 profile create 命令并绑定参数。
func New(options *adminclient.Options) *cobra.Command {
	const defaultProfileColor = "teal"
	var from string
	create := &cobra.Command{
		Use:   "create <name>",
		Short: "Create a profile",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return options.Call(cmd, http.MethodPost, adminapi.Prefix+"/profiles", struct {
				Name     string `json:"name"`
				Color    string `json:"color"`
				CopyFrom string `json:"copy_from,omitempty"`
			}{args[0], defaultProfileColor, from})
		},
	}
	create.Flags().StringVar(&from, "from", "", "profile ID to copy")
	return create
}
