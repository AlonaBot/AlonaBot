// Package list 定义 `alonabot admin list` 命令。
package list

import (
	"net/http"

	"github.com/AlonaBot/AlonaBot/internal/cli/internal/adminclient"
	"github.com/AlonaBot/AlonaBot/internal/shared/adminapi"
	"github.com/spf13/cobra"
)

// New 构造 admin list 命令并绑定参数。
func New(options *adminclient.Options) *cobra.Command {
	list := &cobra.Command{
		Use:   "list",
		Short: "List Core administrators",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return options.Call(cmd, http.MethodGet, adminapi.Prefix+"/admins", nil)
		},
	}
	list.Flags().StringVar(&options.AdminURL, "admin-url", "", "Local Core connection URL (default: listen in core_config.json)")
	return list
}
