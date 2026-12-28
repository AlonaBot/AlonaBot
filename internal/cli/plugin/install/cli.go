// Package install 定义 `alonabot plugin install` 命令。
package install

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/cli/internal/adminclient"
	"github.com/AlonaBot/AlonaBot/internal/cli/plugin/internal/sourceflags"
	"github.com/AlonaBot/AlonaBot/internal/core/packages"
	"github.com/AlonaBot/AlonaBot/internal/shared/adminapi"
	"github.com/spf13/cobra"
)

// New 构造 plugin install 命令并绑定参数。
func New(options *adminclient.Options) *cobra.Command {
	command := &cobra.Command{Use: "install [archive|component-id]", Short: "Install a local archive, a bundled component ID, or the unique package in the current directory", Args: cobra.MaximumNArgs(1)}
	var yes bool
	command.Flags().BoolVar(&yes, "yes", false, "confirm the operation and its affected objects")
	var source, archive string
	sourceflags.Bind(command)
	command.Flags().StringVar(&source, "source", "", "GitHub repository owner/repo")
	command.Flags().StringVar(&archive, "archive", "", "local package archive")
	var replace bool
	command.Flags().BoolVar(&replace, "replace", false, "replace an installed component of the same kind")
	command.RunE = func(cmd *cobra.Command, args []string) error {
		selectedArchive := archive
		var expectedID string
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
		candidate, err := sourceflags.Request(selectedArchive, source)
		if err != nil {
			return err
		}
		candidate.Confirm, candidate.Replace, candidate.ID = yes, replace, expectedID
		sourceflags.Apply(cmd, &candidate)
		return options.Call(cmd, http.MethodPost, adminapi.Prefix+"/packages/install", candidate)
	}
	return command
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
	req, err := packages.BundledPackage(directory, id)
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
