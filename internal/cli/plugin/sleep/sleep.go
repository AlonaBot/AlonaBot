// Package sleep 定义 `alonabot plugin sleep` 命令。
package sleep

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"

	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	"github.com/AlonaBot/AlonaBot/internal/cli/internal/adminclient"
	"github.com/AlonaBot/AlonaBot/internal/cli/internal/exit"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/shared/httpapi"
	"github.com/spf13/cobra"
)

type sleepPlugin struct {
	ID      string          `json:"id"`
	Policy  json.RawMessage `json:"policy"`
	Runtime json.RawMessage `json:"runtime"`
}

// New 构造查询和更新组件休眠策略的子命令。
func New(options *adminclient.Options) *cobra.Command {
	return &cobra.Command{
		Use:   "sleep [ID] [never|auto|duration]",
		Short: "Read or change plugin sleep policies",
		Long:  "Read or change plugin/agent sleep policies. Omitted sleep_capable defaults to true; explicit false requires residency. Automatic admission also checks routes and activity. A positive per-component duration overrides resident-route restrictions with warnings.",
		Args:  cobra.RangeArgs(0, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 2 {
				path := httpapi.Prefix + "/plugins/" + url.PathEscape(args[0]) + "/sleep-policy"
				if args[1] == "auto" {
					return options.Call(cmd, http.MethodDelete, path, nil)
				}
				return options.Call(cmd, http.MethodPut, path, struct {
					Policy string `json:"policy"`
				}{args[1]})
			}

			client, err := options.Connect(true)
			if err != nil {
				return err
			}
			if len(args) == 1 {
				plugin, err := readSleep(client, cmd.Context(), args[0])
				if err != nil {
					return exit.Fail(err)
				}
				return exit.Fail(json.NewEncoder(cmd.OutOrStdout()).Encode(plugin))
			}

			// 全部请求成功后才输出，避免部分列表被误读为完整结果。
			sleep, err := client.Request(cmd.Context(), http.MethodGet, httpapi.Prefix+"/core/sleep", nil)
			if err != nil {
				return exit.Fail(err)
			}
			raw, err := client.Request(cmd.Context(), http.MethodGet, httpapi.Prefix+"/packages", nil)
			if err != nil {
				return exit.Fail(err)
			}

			var packages []struct {
				ID          string
				Role        manifest.Role
				Uninstalled bool
			}
			if err := json.Unmarshal(raw, &packages); err != nil {
				return exit.Fail(err)
			}

			plugins := make([]sleepPlugin, 0)
			for _, in := range packages {
				if in.Uninstalled || in.Role != component.RolePlugin && in.Role != component.RoleAgent {
					continue
				}
				plugin, err := readSleep(client, cmd.Context(), in.ID)
				if err != nil {
					return exit.Fail(err)
				}
				plugins = append(plugins, plugin)
			}

			return exit.Fail(json.NewEncoder(cmd.OutOrStdout()).Encode(struct {
				Sleep   json.RawMessage `json:"sleep"`
				Plugins []sleepPlugin   `json:"plugins"`
			}{sleep, plugins}))
		},
	}
}

// readSleep 获取目标组件的休眠策略及运行状态。
func readSleep(c *adminclient.Client, ctx context.Context, id string) (sleepPlugin, error) {
	path := httpapi.Prefix + "/plugins/" + url.PathEscape(id)
	policy, err := c.Request(ctx, http.MethodGet, path+"/sleep-policy", nil)
	if err != nil {
		return sleepPlugin{}, err
	}
	rt, err := c.Request(ctx, http.MethodGet, path+"/runtime", nil)
	if err != nil {
		return sleepPlugin{}, err
	}
	return sleepPlugin{ID: id, Policy: policy, Runtime: rt}, nil
}
