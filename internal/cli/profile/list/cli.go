// Package list 定义 `alonabot profile list` 命令。
package list

import (
	"net/http"

	"github.com/AlonaBot/AlonaBot/internal/cli/internal/adminclient"
	"github.com/AlonaBot/AlonaBot/internal/shared/adminapi"
	"github.com/spf13/cobra"
)

// New 构造 profile list 命令并绑定参数。
func New(options *adminclient.Options) *cobra.Command {
	list := func(cmd *cobra.Command, _ []string) error {
		return options.Call(cmd, http.MethodGet, adminapi.Prefix+"/profiles", nil)
	}
	return &cobra.Command{Use: "list", Short: "List profiles and session counts", Args: cobra.NoArgs, RunE: list}
}
