package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/adminapi"
	"github.com/AlonaBot/AlonaBot/internal/core/manage"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/spf13/cobra"
)

type sleepPlugin struct {
	ID      string          `json:"id"`
	Policy  json.RawMessage `json:"policy"`
	Runtime json.RawMessage `json:"runtime"`
}

// newPluginCommand 构造已安装组件管理命名空间（主名 plugin，等价别名 component）。
func newPluginCommand() *cobra.Command {
	options := &managementOptions{}
	group := &cobra.Command{
		Use:     "plugin",
		Aliases: []string{"component"},
		Short:   "Manage installed components (plugins, adapters, agents and WebUI)",
		GroupID: groupManagement,
		Args:    cobra.NoArgs,
		RunE:    func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	options.bindPersistent(group)

	group.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "List installed components",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return options.call(cmd, http.MethodGet, adminapi.Prefix+"/packages", nil)
		},
	})
	group.AddCommand(packageActionCommands(options)...)
	group.AddCommand(newPluginSleepCommand(options))
	return group
}

// packageActionCommands 构造组件安装、启停、更新、回滚与卸载子命令。
func packageActionCommands(options *managementOptions) []*cobra.Command {
	var commands []*cobra.Command
	for _, action := range []string{"install", "enable", "disable", "restart", "uninstall", "pin", "reload", "update", "rollback"} {
		// 1. 按操作开放参数，限定执行回调接收的参数形状。
		var yes, replace, purgeData, purgeAll, manualMigrationApproved bool
		var source, archive string
		command := &cobra.Command{Use: action + " <id>", Short: pluginActionShort(action), Args: cobra.ExactArgs(1)}
		switch action {
		case "install", "disable", "uninstall", "update", "rollback":
			command.Flags().BoolVar(&yes, "yes", false, "confirm the operation and its affected objects")
		}
		if action == "install" || action == "update" {
			installMirrorFlags(command)
			command.Flags().StringVar(&source, "source", "", "GitHub repository owner/repo")
			command.Flags().StringVar(&archive, "archive", "", "local package archive")
			if action == "install" {
				command.Use = "install [archive|component-id]"
				command.Args = cobra.MaximumNArgs(1)
				command.Flags().BoolVar(&replace, "replace", false, "replace an installed component of the same kind")
			}
		}
		if action == "reload" || action == "update" || action == "rollback" {
			command.Flags().BoolVar(&manualMigrationApproved, "manual-migration-approved", false, "confirm external data has been backed up for this candidate (disable the component first)")
		}
		if action == "uninstall" {
			command.Flags().BoolVar(&purgeData, "purge-data", false, "also delete managed data")
			command.Flags().BoolVar(&purgeAll, "purge", false, "also delete managed data, configuration and installation binding")
			command.MarkFlagsMutuallyExclusive("purge-data", "purge")
		}
		if action == "pin" {
			command.Use = "pin <id> [version]"
			command.Args = cobra.RangeArgs(1, 2)
		}
		if action == "rollback" {
			command.Use = "rollback <id> <generation>"
			command.Args = cobra.ExactArgs(2)
		}

		// 2. 构造管理请求；安装和更新还需从参数解析候选来源。
		command.RunE = func(cmd *cobra.Command, args []string) error {
			request := make(map[string]any)
			if yes {
				request["confirm"] = true
			}
			if manualMigrationApproved {
				request["manual_migration_approved"] = true
			}
			if action != "install" {
				request["id"] = args[0]
			}
			if action == "pin" {
				constraint := ""
				if len(args) > 1 {
					constraint = args[1]
				}
				request["constraint"] = constraint
			}
			if action == "rollback" {
				request["generation"] = args[1]
			}
			if action == "uninstall" {
				purge := manage.PurgeNone
				if purgeData {
					purge = manage.PurgeData
				}
				if purgeAll {
					purge = manage.PurgeAll
				}
				request["purge"] = purge
			}

			var body any = request
			if action == "install" || action == "update" {
				selectedArchive := archive
				var expectedID string
				if action == "install" {
					if len(args) != 0 && (archive != "" || source != "") {
						return errors.New("install argument, --archive and --source are mutually exclusive")
					}
					if source == "" && archive == "" {
						var argument string
						if len(args) != 0 {
							argument = args[0]
						}
						var err error
						selectedArchive, expectedID, err = discoverInstallArchive(argument)
						if err != nil {
							return err
						}
					}
				}
				candidate, err := localInstallRequest(selectedArchive, source)
				if err != nil {
					return err
				}
				candidate.Confirm, candidate.Replace, candidate.ID = yes, replace, expectedID
				applyInstallMirrorFlags(cmd, &candidate)
				if action == "install" {
					body = candidate
				} else {
					request["install"] = candidate
				}
			}

			return options.call(cmd, http.MethodPost, adminapi.Prefix+"/packages/"+action, body)
		}

		commands = append(commands, command)
	}
	return commands
}

// pluginActionShort 返回组件各操作子命令的简短帮助说明。
func pluginActionShort(action string) string {
	switch action {
	case "install":
		return "Install a local archive, a bundled component ID, or the unique package in the current directory"
	case "enable":
		return "Enable an installed component"
	case "disable":
		return "Disable an installed component"
	case "restart":
		return "Restart an installed component process"
	case "reload":
		return "Apply pending configuration changes to an installed component"
	case "update":
		return "Update an installed component"
	case "rollback":
		return "Roll back an installed component to a previous generation"
	case "pin":
		return "Pin or unpin an installed component version"
	case "uninstall":
		return "Uninstall an installed component"
	default:
		return "Manage installed components"
	}
}

// newPluginSleepCommand 构造查询和更新组件休眠策略的子命令。
func newPluginSleepCommand(options *managementOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "sleep [ID] [never|auto|duration]",
		Short: "Read or change plugin sleep policies",
		Long:  "Read or change plugin/agent sleep policies. Omitted sleep_capable defaults to true; explicit false requires residency. Automatic admission also checks routes and activity. A positive per-component duration overrides resident-route restrictions with warnings.",
		Args:  cobra.RangeArgs(0, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 2 {
				path := adminapi.Prefix + "/plugins/" + url.PathEscape(args[0]) + "/sleep-policy"
				if args[1] == "auto" {
					return options.call(cmd, http.MethodDelete, path, nil)
				}
				return options.call(cmd, http.MethodPut, path, struct {
					Policy string `json:"policy"`
				}{args[1]})
			}

			client, err := options.client(true)
			if err != nil {
				return err
			}
			if len(args) == 1 {
				plugin, err := client.sleepPlugin(cmd.Context(), args[0])
				if err != nil {
					return fail(err)
				}
				return fail(json.NewEncoder(cmd.OutOrStdout()).Encode(plugin))
			}

			// 全部请求成功后才输出，避免部分列表被误读为完整结果。
			sleep, err := client.request(cmd.Context(), http.MethodGet, adminapi.Prefix+"/core/sleep", nil)
			if err != nil {
				return fail(err)
			}
			raw, err := client.request(cmd.Context(), http.MethodGet, adminapi.Prefix+"/packages", nil)
			if err != nil {
				return fail(err)
			}

			var packages []manage.Package
			if err := json.Unmarshal(raw, &packages); err != nil {
				return fail(err)
			}

			plugins := make([]sleepPlugin, 0)
			for _, in := range packages {
				if in.Uninstalled || in.Role != component.RolePlugin && in.Role != component.RoleAgent {
					continue
				}
				plugin, err := client.sleepPlugin(cmd.Context(), in.ID)
				if err != nil {
					return fail(err)
				}
				plugins = append(plugins, plugin)
			}

			return fail(json.NewEncoder(cmd.OutOrStdout()).Encode(struct {
				Sleep   json.RawMessage `json:"sleep"`
				Plugins []sleepPlugin   `json:"plugins"`
			}{sleep, plugins}))
		},
	}
}

// sleepPlugin 获取目标组件的休眠策略及运行状态。
func (c *managementClient) sleepPlugin(ctx context.Context, id string) (sleepPlugin, error) {
	path := adminapi.Prefix + "/plugins/" + url.PathEscape(id)
	policy, err := c.request(ctx, http.MethodGet, path+"/sleep-policy", nil)
	if err != nil {
		return sleepPlugin{}, err
	}
	rt, err := c.request(ctx, http.MethodGet, path+"/runtime", nil)
	if err != nil {
		return sleepPlugin{}, err
	}
	return sleepPlugin{ID: id, Policy: policy, Runtime: rt}, nil
}

// discoverInstallArchive 只读定位安装输入，包内身份与归档预检交给管理服务。
func discoverInstallArchive(argument string) (string, string, error) {
	// 显式参数优先按本地文件解释，其次按发行包中的组件 ID 查找。
	if argument != "" {
		info, err := os.Stat(argument)
		if err == nil && info.Mode().IsRegular() {
			return argument, "", nil
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", "", err
		}
		if _, err := validate.PluginID(argument); err != nil {
			return "", "", err
		}

		executable, err := os.Executable()
		if err != nil {
			return "", "", err
		}
		archive, err := bundledInstallArchive(filepath.Join(filepath.Dir(executable), "packages"), argument)
		return archive, argument, err
	}

	// 未给参数时以当前目录为搜索根，有工程 manifest 时改用 bin。搜索也包含根目录的直接子目录。
	directory, err := os.Getwd()
	if err != nil {
		return "", "", err
	}
	raw, err := os.ReadFile(filepath.Join(directory, "plugin.yaml"))
	if err == nil {
		if _, projectErr := manifest.ParseProject(raw); projectErr == nil {
			directory = filepath.Join(directory, "bin")
		} else if _, packageErr := manifest.Parse(raw); packageErr != nil {
			return "", "", projectErr
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", "", err
	}

	entries, err := os.ReadDir(directory)
	if err != nil {
		return "", "", fmt.Errorf("search packages in %s; candidates: []: %w", directory, err)
	}
	directories := []string{directory}
	for _, entry := range entries {
		if entry.IsDir() {
			directories = append(directories, filepath.Join(directory, entry.Name()))
		}
	}

	var candidates []string
	for _, dir := range directories {
		archives, err := platformArchives(dir)
		if err != nil {
			return "", "", err
		}
		candidates = append(candidates, archives...)
	}

	if len(candidates) != 1 {
		return "", "", fmt.Errorf("expected one package for %s/%s in %s; candidates: %v", runtime.GOOS, runtime.GOARCH, directory, candidates)
	}
	return candidates[0], "", nil
}

// bundledInstallArchive 在内置组件目录中定位当前平台的安装包。
func bundledInstallArchive(directory, id string) (string, error) {
	entries, err := os.ReadDir(directory)
	if err != nil {
		return "", fmt.Errorf("find bundled component %q in %s; available official components: []: %w", id, directory, err)
	}
	var available []string
	for _, entry := range entries {
		if entry.IsDir() {
			available = append(available, entry.Name())
		}
	}
	req, err := manage.BundledPackage(directory, id)
	if err != nil {
		return "", fmt.Errorf("find bundled component %q in %s; available official components: %v: %w", id, directory, available, err)
	}
	return req.Archive, nil
}

// platformArchives 枚举目录中与当前平台匹配的安装包。
func platformArchives(directory string) ([]string, error) {
	entries, err := os.ReadDir(directory)
	if err != nil {
		return nil, err
	}
	var archives []string
	for _, entry := range entries {
		if entry.Type().IsRegular() && (strings.HasSuffix(entry.Name(), "-any.tar.gz") || strings.HasSuffix(entry.Name(), "-"+runtime.GOOS+"-"+runtime.GOARCH+".tar.gz")) {
			archives = append(archives, filepath.Join(directory, entry.Name()))
		}
	}
	return archives, nil
}

// localInstallRequest 将本地包路径及来源转换为管理安装请求。
func localInstallRequest(archive, source string) (manage.InstallRequest, error) {
	req := manage.InstallRequest{Source: source}
	if source != "" && archive != "" {
		return req, errors.New("--source and --archive are mutually exclusive")
	}
	if archive == "" {
		return req, nil
	}
	var err error
	req.Archive, err = filepath.Abs(archive)
	return req, err
}

// installMirrorFlags 登记可覆盖的安装下载镜像参数。
func installMirrorFlags(command *cobra.Command) {
	command.Flags().String("github-api-base", "", "GitHub API base for this operation (empty: official API)")
	command.Flags().String("github-download-prefix", "", "Prefix prepended to the original GitHub asset URL for this operation (empty: direct download)")
}

// applyInstallMirrorFlags 将显式传入的镜像参数写入安装请求。
func applyInstallMirrorFlags(command *cobra.Command, request *manage.InstallRequest) {
	if command.Flags().Changed("github-api-base") {
		value, _ := command.Flags().GetString("github-api-base")
		request.GitHubAPIBase = &value
	}
	if command.Flags().Changed("github-download-prefix") {
		value, _ := command.Flags().GetString("github-download-prefix")
		request.GitHubDownloadPrefix = &value
	}
}
