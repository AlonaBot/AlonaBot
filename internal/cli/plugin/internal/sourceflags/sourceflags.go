// Package sourceflags 解析安装与更新共用的来源和镜像参数。
package sourceflags

import (
	"errors"
	"path/filepath"

	"github.com/AlonaBot/AlonaBot/internal/shared/adminapi"
	"github.com/spf13/cobra"
)

// Request 将本地包路径及来源转换为管理安装请求。
func Request(archive, source string) (adminapi.InstallRequest, error) {
	req := adminapi.InstallRequest{Source: source}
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

// Bind 登记可覆盖的安装下载镜像参数。
func Bind(command *cobra.Command) {
	command.Flags().String("github-api-base", "", "GitHub API base for this operation (empty: official API)")
	command.Flags().String("github-download-prefix", "", "Prefix prepended to the original GitHub asset URL for this operation (empty: direct download)")
}

// Apply 将显式传入的镜像参数写入安装请求。
func Apply(command *cobra.Command, request *adminapi.InstallRequest) {
	if command.Flags().Changed("github-api-base") {
		value, _ := command.Flags().GetString("github-api-base")
		request.GitHubAPIBase = &value
	}
	if command.Flags().Changed("github-download-prefix") {
		value, _ := command.Flags().GetString("github-download-prefix")
		request.GitHubDownloadPrefix = &value
	}
}
