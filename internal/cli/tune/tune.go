// Package tune 定义 `alonabot tune` 命令。
package tune

import (
	"github.com/AlonaBot/AlonaBot/internal/cli/tune/list"
	"github.com/AlonaBot/AlonaBot/internal/shared/tune"
	"github.com/spf13/cobra"
)

// New 构造查看调优参数表的命令。
func New(values *tune.Values) *cobra.Command {
	tuneCmd := &cobra.Command{
		Use:     "tune",
		Short:   "Inspect Core tuning parameters",
		GroupID: "core",
		Args:    cobra.NoArgs,
		RunE:    func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	tuneCmd.AddCommand(list.New(values))
	return tuneCmd
}
