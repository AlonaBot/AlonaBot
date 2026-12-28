// Package plugin 定义 `alonabot plugin` 命令。
package plugin

import (
	"github.com/AlonaBot/AlonaBot/internal/cli/internal/adminclient"
	"github.com/AlonaBot/AlonaBot/internal/cli/plugin/disable"
	"github.com/AlonaBot/AlonaBot/internal/cli/plugin/enable"
	"github.com/AlonaBot/AlonaBot/internal/cli/plugin/install"
	"github.com/AlonaBot/AlonaBot/internal/cli/plugin/list"
	"github.com/AlonaBot/AlonaBot/internal/cli/plugin/pin"
	"github.com/AlonaBot/AlonaBot/internal/cli/plugin/reload"
	"github.com/AlonaBot/AlonaBot/internal/cli/plugin/restart"
	"github.com/AlonaBot/AlonaBot/internal/cli/plugin/rollback"
	"github.com/AlonaBot/AlonaBot/internal/cli/plugin/sleep"
	"github.com/AlonaBot/AlonaBot/internal/cli/plugin/uninstall"
	"github.com/AlonaBot/AlonaBot/internal/cli/plugin/update"
	"github.com/spf13/cobra"
)

// New 构造已安装组件管理命名空间（主名 plugin，等价别名 component）。
func New() *cobra.Command {
	options := &adminclient.Options{}
	group := &cobra.Command{
		Use:     "plugin",
		Aliases: []string{"component"},
		Short:   "Manage installed components (plugins, adapters, agents and WebUI)",
		GroupID: "management",
		Args:    cobra.NoArgs,
		RunE:    func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	options.BindPersistent(group)

	group.AddCommand(list.New(options), install.New(options), enable.New(options), disable.New(options), restart.New(options), uninstall.New(options), pin.New(options), reload.New(options), update.New(options), rollback.New(options), sleep.New(options))
	return group
}
