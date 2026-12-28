// Package level 定义 `alonabot logs level` 命令。
package level

import (
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/AlonaBot/AlonaBot/internal/cli/internal/adminclient"
	"github.com/AlonaBot/AlonaBot/internal/cli/internal/exit"
	"github.com/AlonaBot/AlonaBot/internal/shared/adminapi"
	"github.com/spf13/cobra"
)

type logLevelSettings struct {
	Global  string            `json:"global"`
	Sources map[string]string `json:"sources"`
}

// New 构造查询或调整全局及按来源日志级别的子命令。
func New(options *adminclient.Options) *cobra.Command {
	return &cobra.Command{
		Use:   "level [ID] [LEVEL]",
		Short: "Inspect or update output levels (ID global selects Core)",
		Args:  cobra.MaximumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := options.Connect(true)
			if err != nil {
				return err
			}

			method := http.MethodGet
			var body any
			if len(args) == 2 {
				method = http.MethodPut
				if args[0] == "global" {
					body = map[string]any{"global": args[1]}
				} else {
					body = map[string]any{"sources": map[string]string{args[0]: args[1]}}
				}
			}

			raw, err := client.Request(cmd.Context(), method, adminapi.Prefix+"/logs/levels", body)
			if err != nil {
				return exit.Fail(err)
			}
			if len(args) != 1 {
				_, err = fmt.Fprintln(cmd.OutOrStdout(), string(raw))
				return exit.Fail(err)
			}

			var levels logLevelSettings
			if err := json.Unmarshal(raw, &levels); err != nil {
				return exit.Fail(err)
			}
			value := levels.Global
			if args[0] != "global" {
				value = levels.Sources[args[0]]
				if value == "" {
					value = "inherit"
				}
			}
			_, err = fmt.Fprintln(cmd.OutOrStdout(), value)
			return exit.Fail(err)
		},
	}
}
