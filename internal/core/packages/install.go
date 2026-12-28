package packages

import (
	"slices"

	"github.com/AlonaBot/AlonaBot/contracts/manifest"
)

// InstallRequest 指定本地归档，或由 Core 下载的 GitHub 来源。
type InstallRequest struct {
	Expected             *InstallTarget `json:",omitempty"`
	RecommendedVersion   string         `json:",omitempty"`                       // 选装预览时比较适配器的实际版本。
	GitHubAPIBase        *string        `json:"github_api_base,omitempty"`        // nil 沿用 Core 设置，空串使用官方 API。
	GitHubDownloadPrefix *string        `json:"github_download_prefix,omitempty"` // nil 沿用 Core 设置，空串直连原资产。
	Archive              string
	Source               string // GitHub 的 owner/repo；本地安装时留空。
	ID                   string // 自动预装时指定期望的组件身份。
	Replace, Confirm     bool
	Build                bool   // 从 Source 的源码构建，而不是下载最新 Release 资产。
	Ref                  string // 构建的分支、标签或提交；空串为默认分支。仅用于 Build。
}

// InstallTarget 固定用户查看的清单身份和适配器建议。
type InstallTarget struct {
	ID, Source, Version, AdapterID, Commit string
	Role                                   manifest.Role
	Platforms                              []string
	Adapters                               []manifest.AdapterHint
}

// Matches 核对预览身份和声明，生成器省略的空列表与显式空列表等价。
func (target *InstallTarget) Matches(m *manifest.Manifest, commit string) bool {
	return target.ID == m.ID && target.Role == m.Role && target.Source == m.Source && target.Version == m.Version &&
		target.AdapterID == m.AdapterID && target.Commit == commit && slices.Equal(target.Platforms, m.Platforms) && slices.Equal(target.Adapters, m.Adapters)
}
