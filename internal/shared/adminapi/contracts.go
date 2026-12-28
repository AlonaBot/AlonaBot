package adminapi

import (
	"slices"

	"github.com/AlonaBot/AlonaBot/contracts/manifest"
)

// CoreUpdateState 表示 Core 自更新流水线的当前阶段。
type CoreUpdateState string

const (
	// CoreUpdateIdle 表示本次进程尚未启动自更新。
	CoreUpdateIdle CoreUpdateState = "idle"
	// CoreUpdateChecking 核对发行资产与 WebUI 管理 API 兼容信息。
	CoreUpdateChecking CoreUpdateState = "checking"
	// CoreUpdateDownloading 下载并累计归档字节数。
	CoreUpdateDownloading CoreUpdateState = "downloading"
	// CoreUpdateVerifying 解压并执行候选二进制的版本预检。
	CoreUpdateVerifying CoreUpdateState = "verifying"
	// CoreUpdateApplying 发布备份并原子替换启动路径。
	CoreUpdateApplying CoreUpdateState = "applying"
	// CoreUpdateRestarting 将完成替换的进程交给重启入口。
	CoreUpdateRestarting CoreUpdateState = "restarting"
	// CoreUpdateFailed 保留本次更新失败的完整错误。
	CoreUpdateFailed CoreUpdateState = "failed"
)

// CoreUpdateStatus 描述当前或最近一次 Core 自更新的执行状态与下载进度。
type CoreUpdateStatus struct {
	State                CoreUpdateState `json:"state"`
	CurrentVersion       string          `json:"current_version"`
	TargetVersion        string          `json:"target_version"`
	DownloadedBytes      int64           `json:"downloaded_bytes"`
	TotalBytes           int64           `json:"total_bytes"`          // 发行元数据未提供大小时，在下载结束后填入实际字节数。
	StartedAt            string          `json:"started_at,omitempty"` // UTC RFC3339；尚未更新时为空。
	Error                string          `json:"error"`
	AdminAPIMajorWarning string          `json:"admin_api_major_warning,omitempty"`
}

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

// PurgeScope 选择卸载后保留的数据与配置。
type PurgeScope int

const (
	PurgeNone PurgeScope = iota // 保留数据、配置与来源绑定。
	PurgeData                   // 另外删除代次、数据库与运行数据。
	PurgeAll                    // 另外删除配置与安装绑定。
)

// Page 描述当前发行代次可访问的扩展页面。
type Page struct {
	ComponentID string `json:"component_id"`
	ID          string `json:"id"`
	Title       string `json:"title"`
	Icon        string `json:"icon,omitempty"`
	Entry       string `json:"entry"`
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

// Package 返回组件的公开管理状态，省略实例配置与凭证。
type Package struct {
	Target                                              *InstallTarget `json:",omitempty"`
	Incompatible                                        []string       `json:",omitempty"`
	ID, AdapterID, Version, Source, PublisherKeyID, Pin string
	Role                                                manifest.Role
	Enabled, Uninstalled, Signed                        bool
	Active, State                                       string
	Name, Description, Author                           string   `json:",omitempty"` // 取自包内 plugin.yaml；读不到时省略。
	AvailableUpdate                                     string   `json:"available_update,omitempty"`
	RuntimeState                                        string   `json:",omitempty"` // 仅插件和 Agent 持久化实际运行状态。
	Warnings                                            []string `json:",omitempty"` // 仅安装结果携带清单警告。
	Affected                                            []string `json:",omitempty"` // 安装时确认的来源信任与同类替换对象。
	Pages                                               []Page   `json:"pages"`
}

// SleepPolicy 返回插件覆盖、生效策略与自动休眠的准入原因，Suspension 单独说明手动休眠。
type SleepPolicy struct {
	Policy          *string    `json:"policy"` // nil 输出 null，表示没有逐插件覆盖。
	EffectivePolicy string     `json:"effective_policy"`
	SleepCapable    bool       `json:"sleep_capable"`
	Eligible        bool       `json:"eligible"`
	Reason          string     `json:"reason"`
	Warnings        []string   `json:"warnings,omitempty"`
	Suspension      Suspension `json:"suspension"`
}

// Suspension 返回手动休眠的资格、不可用原因与常驻路由警告；是否正在运行或忙碌由运行状态和休眠请求判定。
type Suspension struct {
	Eligible bool     `json:"eligible"`
	Reason   string   `json:"reason"`
	Warnings []string `json:"warnings,omitempty"`
}
