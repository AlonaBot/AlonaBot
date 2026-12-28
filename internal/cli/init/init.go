// Package init 定义 `alonabot init` 命令。
package init

import (
	"fmt"

	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	"github.com/AlonaBot/AlonaBot/internal/cli/internal/exit"
	"github.com/AlonaBot/AlonaBot/internal/cli/internal/project"
	"github.com/AlonaBot/AlonaBot/internal/core/app"
	"github.com/AlonaBot/AlonaBot/internal/core/build/pluginkit"
	"github.com/spf13/cobra"
)

// New 构造创建组件工程的开发脚手架命令。
func New() *cobra.Command {
	var id, role, adapterID, module string
	command := &cobra.Command{
		Use:     "init [directory]",
		Short:   "Create a component project in an empty directory",
		GroupID: "development",
		Args:    cobra.MaximumNArgs(1),
	}
	flags := command.Flags()
	flags.StringVar(&id, "id", "", "component ID (default: directory name)")
	flags.StringVar(&role, "role", string(manifest.RolePlugin), "component role: plugin, adapter, agent or webui")
	flags.StringVar(&adapterID, "adapter-id", "", "platform ID (default: component ID for adapters)")
	flags.StringVar(&module, "module", "", "Go module path (default: directory name outside an existing module)")
	command.RunE = func(cmd *cobra.Command, args []string) error {
		dir := project.Directory(args)
		needsSDK, err := pluginkit.Init(cmd.Context(), dir, id, manifest.Role(role), adapterID, module, app.Version())
		if err != nil {
			return exit.Fail(err)
		}
		if needsSDK {
			if _, err := fmt.Fprintln(cmd.OutOrStdout(), "Development CLI: run go get github.com/AlonaBot/AlonaBot@<version> to select an SDK version."); err != nil {
				return exit.Fail(err)
			}
		}
		_, err = fmt.Fprintln(cmd.OutOrStdout(), "Created component project. Change source in plugin.yaml before publishing.")
		return exit.Fail(err)
	}
	return command
}
