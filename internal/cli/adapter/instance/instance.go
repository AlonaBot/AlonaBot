// Package instance 定义 `alonabot adapter instance` 命令。
package instance

import (
	"github.com/AlonaBot/AlonaBot/internal/cli/adapter/instance/create"
	removeitem "github.com/AlonaBot/AlonaBot/internal/cli/adapter/instance/delete"
	"github.com/AlonaBot/AlonaBot/internal/cli/adapter/instance/list"
	"github.com/AlonaBot/AlonaBot/internal/cli/adapter/instance/start"
	"github.com/AlonaBot/AlonaBot/internal/cli/adapter/instance/stop"
	"github.com/AlonaBot/AlonaBot/internal/cli/internal/adminclient"
	"github.com/spf13/cobra"
)

// New 构造 adapter instance 命令并绑定参数。
func New(options *adminclient.Options) *cobra.Command {
	instance := &cobra.Command{
		Use:   "instance",
		Short: "List, create or manage Adapter instances",
		Args:  cobra.NoArgs,
		RunE:  func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	instance.AddCommand(list.New(options), create.New(options), removeitem.New(options), start.New(options), stop.New(options))
	return instance
}
