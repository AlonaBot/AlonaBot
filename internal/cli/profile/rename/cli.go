// Package rename 定义 `alonabot profile rename` 命令。
package rename

import (
	"net/http"
	"net/url"

	"github.com/AlonaBot/AlonaBot/internal/cli/internal/adminclient"
	"github.com/AlonaBot/AlonaBot/internal/shared/adminapi"
	"github.com/spf13/cobra"
)

// New 构造 profile rename 命令并绑定参数。
func New(options *adminclient.Options) *cobra.Command {
	return &cobra.Command{
		Use:   "rename <id> <name>",
		Short: "Rename a profile",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return options.Call(cmd, http.MethodPatch, adminapi.Prefix+"/profiles/"+url.PathEscape(args[0]), struct {
				Name string `json:"name"`
			}{args[1]})
		},
	}

}
