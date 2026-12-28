// Package profile 定义 `alonabot profile` 命令。
package profile

import (
	"github.com/AlonaBot/AlonaBot/internal/cli/internal/adminclient"
	"github.com/AlonaBot/AlonaBot/internal/cli/profile/assign"
	"github.com/AlonaBot/AlonaBot/internal/cli/profile/create"
	removeitem "github.com/AlonaBot/AlonaBot/internal/cli/profile/delete"
	"github.com/AlonaBot/AlonaBot/internal/cli/profile/list"
	"github.com/AlonaBot/AlonaBot/internal/cli/profile/rename"
	"github.com/AlonaBot/AlonaBot/internal/cli/profile/set"
	"github.com/AlonaBot/AlonaBot/internal/cli/profile/unassign"
	"github.com/AlonaBot/AlonaBot/internal/cli/profile/unset"
	"github.com/spf13/cobra"
)

// New 构造 Profile 管理和待生效覆盖的命名空间命令。
func New() *cobra.Command {
	options := &adminclient.Options{}
	command := &cobra.Command{
		Use:     "profile",
		Short:   "Manage conversation profiles",
		GroupID: "management",
		Args:    cobra.NoArgs,
	}
	options.BindPersistent(command)

	listing := list.New(options)
	command.RunE = listing.RunE
	command.AddCommand(listing, create.New(options), rename.New(options), removeitem.New(options), assign.New(options), unassign.New(options), set.New(options), unset.New(options))
	return command
}
