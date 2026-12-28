package lifecycle

// UpdateState 表示 Core 自更新流水线的当前阶段。
type UpdateState string

const (
	// UpdateIdle 表示本次进程尚未启动自更新。
	UpdateIdle UpdateState = "idle"
	// UpdateChecking 核对发行资产与 WebUI 管理 API 兼容信息。
	UpdateChecking UpdateState = "checking"
	// UpdateDownloading 下载并累计归档字节数。
	UpdateDownloading UpdateState = "downloading"
	// UpdateVerifying 解压并执行候选二进制的版本预检。
	UpdateVerifying UpdateState = "verifying"
	// UpdateApplying 发布备份并原子替换启动路径。
	UpdateApplying UpdateState = "applying"
	// UpdateRestarting 将完成替换的进程交给重启入口。
	UpdateRestarting UpdateState = "restarting"
	// UpdateFailed 保留本次更新失败的完整错误。
	UpdateFailed UpdateState = "failed"
)

// UpdateStatus 描述当前或最近一次 Core 自更新的执行状态与下载进度。
type UpdateStatus struct {
	State                UpdateState `json:"state"`
	CurrentVersion       string      `json:"current_version"`
	TargetVersion        string      `json:"target_version"`
	DownloadedBytes      int64       `json:"downloaded_bytes"`
	TotalBytes           int64       `json:"total_bytes"`          // 发行元数据未提供大小时，在下载结束后填入实际字节数。
	StartedAt            string      `json:"started_at,omitempty"` // UTC RFC3339；尚未更新时为空。
	Error                string      `json:"error"`
	AdminAPIMajorWarning string      `json:"admin_api_major_warning,omitempty"`
}
