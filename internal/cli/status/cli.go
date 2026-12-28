// Package status 定义 `alonabot status` 命令。
package status

import (
	"encoding/json"
	"net/http"

	"github.com/AlonaBot/AlonaBot/internal/cli/internal/adminclient"
	"github.com/AlonaBot/AlonaBot/internal/cli/internal/exit"
	"github.com/AlonaBot/AlonaBot/internal/shared/adminapi"
	"github.com/spf13/cobra"
)

// New 构造查询 Core 运行信息与生命周期能力的根命令。
func New() *cobra.Command {
	options := &adminclient.Options{}
	cmd := &cobra.Command{
		Use:     "status",
		Short:   "Show Core version, environment and lifecycle capabilities",
		GroupID: "core",
		Args:    cobra.NoArgs,
	}
	options.BindFlags(cmd)
	cmd.RunE = func(cmd *cobra.Command, _ []string) error {
		client, err := options.Connect(true)
		if err != nil {
			return err
		}
		coreInfo, err := client.Request(cmd.Context(), http.MethodGet, adminapi.Prefix+"/core", nil)
		if err != nil {
			return exit.Fail(err)
		}
		lifecycle, err := client.Request(cmd.Context(), http.MethodGet, adminapi.Prefix+"/core/lifecycle", nil)
		if err != nil {
			return exit.Fail(err)
		}
		return exit.Fail(json.NewEncoder(cmd.OutOrStdout()).Encode(struct {
			Core      json.RawMessage `json:"core"`
			Lifecycle json.RawMessage `json:"lifecycle"`
		}{Core: coreInfo, Lifecycle: lifecycle}))
	}
	return cmd
}
