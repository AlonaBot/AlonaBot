// Package adapter 定义 `alonabot adapter` 命令。
package adapter

import (
	"github.com/AlonaBot/AlonaBot/internal/cli/adapter/actions"
	"github.com/AlonaBot/AlonaBot/internal/cli/adapter/call"
	"github.com/AlonaBot/AlonaBot/internal/cli/adapter/instance"
	"github.com/AlonaBot/AlonaBot/internal/cli/internal/adminclient"
	"github.com/spf13/cobra"
)

// New 构造 Adapter 实例管理与调试命名空间命令。
func New() *cobra.Command {
	// 在 Adapter 父命令绑定公共管理连接参数。
	options := &adminclient.Options{}
	adapter := &cobra.Command{
		Use:     "adapter",
		Short:   "Manage Adapter instance configuration and debug operations",
		GroupID: "management",
		Args:    cobra.NoArgs,
		RunE:    func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	options.BindPersistent(adapter)

	adapter.AddCommand(actions.New(options), call.New(options), instance.New(options))
	return adapter
}
