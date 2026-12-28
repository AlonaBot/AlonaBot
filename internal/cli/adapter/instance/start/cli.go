// Package start 定义 `alonabot adapter instance start` 命令。
package start

import (
	"net/http"
	"net/url"

	"github.com/AlonaBot/AlonaBot/internal/cli/internal/adminclient"
	"github.com/AlonaBot/AlonaBot/internal/shared/adminapi"
	"github.com/spf13/cobra"
)

// New 构造 adapter instance start 命令并绑定参数。
func New(options *adminclient.Options) *cobra.Command {
	return &cobra.Command{
		Use:   "start <instance-id>",
		Short: "Manage an Adapter instance",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			path := adminapi.Prefix + "/instances/" + url.PathEscape(args[0])
			return options.Call(cmd, http.MethodPost, path+"/start", nil)
		},
	}

}
