// Package admin 定义 `alonabot admin` 命令。
package admin

import (
	"github.com/AlonaBot/AlonaBot/internal/cli/admin/add"
	"github.com/AlonaBot/AlonaBot/internal/cli/admin/list"
	"github.com/AlonaBot/AlonaBot/internal/cli/admin/remove"
	"github.com/AlonaBot/AlonaBot/internal/cli/admin/token"
	"github.com/AlonaBot/AlonaBot/internal/cli/internal/adminclient"
	"github.com/spf13/cobra"
)

// New 构造 Core 管理员与离线管理凭据命令组。
func New() *cobra.Command {
	options := &adminclient.Options{}
	admin := &cobra.Command{
		Use:     "admin",
		Short:   "Manage Core administrators and admin tokens",
		GroupID: "core",
		Args:    cobra.NoArgs,
		RunE:    func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	admin.PersistentFlags().StringVar(&options.DataDir, "data-dir", "data", "Core data directory (settings and persistent credentials)")

	admin.AddCommand(add.New(options), remove.New(options), list.New(options), token.New(&options.DataDir))
	return admin
}
