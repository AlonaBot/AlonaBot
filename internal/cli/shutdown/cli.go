// Package shutdown 定义 `alonabot shutdown` 命令。
package shutdown

import (
	"errors"
	"net/http"

	"github.com/AlonaBot/AlonaBot/internal/cli/internal/adminclient"
	"github.com/AlonaBot/AlonaBot/internal/shared/adminapi"
	"github.com/spf13/cobra"
)

// New 构造优雅停止运行中 Core 进程的根命令。
func New() *cobra.Command {
	options := &adminclient.Options{}
	var yes bool
	cmd := &cobra.Command{
		Use:     "shutdown",
		Short:   "Shut down the running AlonaBot Core process",
		GroupID: "core",
		Args:    cobra.NoArgs,
	}
	options.BindFlags(cmd)
	cmd.Flags().BoolVar(&yes, "yes", false, "confirm shutting down Core")
	cmd.RunE = func(cmd *cobra.Command, _ []string) error {
		if !yes {
			return errors.New("shutdown requires --yes")
		}
		return options.Call(cmd, http.MethodPost, adminapi.Prefix+"/core/lifecycle/shutdown", struct {
			Confirm bool `json:"confirm"`
		}{Confirm: true})
	}
	return cmd
}
