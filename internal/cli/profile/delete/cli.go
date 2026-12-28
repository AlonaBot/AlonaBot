// Package delete 定义 `alonabot profile delete` 命令。
package delete

import (
	"net/http"
	"net/url"

	"github.com/AlonaBot/AlonaBot/internal/cli/internal/adminclient"
	"github.com/AlonaBot/AlonaBot/internal/shared/adminapi"
	"github.com/spf13/cobra"
)

// New 构造 profile delete 命令并绑定参数。
func New(options *adminclient.Options) *cobra.Command {
	return &cobra.Command{
		Use:   "delete <id>",
		Short: "Delete a profile",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return options.Call(cmd, http.MethodDelete, adminapi.Prefix+"/profiles/"+url.PathEscape(args[0]), nil)
		},
	}

}
