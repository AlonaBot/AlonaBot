// Package restart 定义 `alonabot restart` 命令。
package restart

import (
	"net/http"

	"github.com/AlonaBot/AlonaBot/internal/cli/internal/adminclient"
	"github.com/AlonaBot/AlonaBot/internal/shared/adminapi"
	"github.com/spf13/cobra"
)

// New 构造重启运行中 Core 进程的根命令。
func New() *cobra.Command {
	options := &adminclient.Options{}
	cmd := &cobra.Command{
		Use:     "restart",
		Short:   "Restart the running AlonaBot Core process",
		GroupID: "core",
		Args:    cobra.NoArgs,
	}
	options.BindFlags(cmd)
	cmd.RunE = func(cmd *cobra.Command, _ []string) error {
		return options.Call(cmd, http.MethodPost, adminapi.Prefix+"/core/lifecycle/restart", nil)
	}
	return cmd
}
