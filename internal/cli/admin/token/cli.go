// Package token 定义 `alonabot admin token` 命令。
package token

import (
	initialize "github.com/AlonaBot/AlonaBot/internal/cli/admin/token/init"
	"github.com/AlonaBot/AlonaBot/internal/cli/admin/token/reset"
	"github.com/AlonaBot/AlonaBot/internal/cli/admin/token/show"
	"github.com/spf13/cobra"
)

// New 构造离线查看、初始化或重置管理凭据的子命令组。
func New(dataDir *string) *cobra.Command {
	group := &cobra.Command{
		Use:   "token",
		Short: "Show, initialize or reset the admin token",
		Args:  cobra.NoArgs,
		RunE:  func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}

	group.AddCommand(initialize.New(dataDir), reset.New(dataDir), show.New(dataDir))
	return group
}
