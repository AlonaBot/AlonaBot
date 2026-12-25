package manage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	"github.com/AlonaBot/AlonaBot/internal/adminapi"
)

const (
	// CoreEnvironmentNative 标识直接启动的宿主机进程。
	CoreEnvironmentNative = "native"
	// CoreEnvironmentContainer 标识由容器运行时启动的进程。
	CoreEnvironmentContainer = "container"
	// CoreEnvironmentManaged 标识由 systemd 或 launchd 托管的进程。
	CoreEnvironmentManaged = "managed"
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

const coreLifecycleResponseGrace = 50 * time.Millisecond // 沿用生命周期响应刷出后的交接间隔。

// CoreLifecycleCapabilities 描述当前 Core 实例支持的生命周期操作与自更新可用性。
type CoreLifecycleCapabilities struct {
	Environment       string `json:"environment"`
	ExecutablePath    string `json:"executable_path"`
	CanRestart        bool   `json:"can_restart"`
	CanShutdown       bool   `json:"can_shutdown"`
	CanSelfUpdate     bool   `json:"can_self_update"`
	UnavailableReason string `json:"unavailable_reason"` // 自更新不可用的原因；可用时为空。
}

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

// CoreLifecycle 提供 Core 二进制路径、开发模式标记、重启能力声明及独立的重启/停机触发入口。
type CoreLifecycle interface {
	// ExecutablePath 返回启动时固定的可执行文件路径。
	ExecutablePath() string
	// DevelopmentMode 报告当前是否运行开发组件或开发 WebUI。
	DevelopmentMode() bool
	// CanRestart 报告宿主入口是否接入重启接管。
	CanRestart() bool
	// RequestRestart 接纳重启信号后立即返回，停机由 Core 主循环执行。
	RequestRestart() error
	// RequestShutdown 接纳停机信号后立即返回。
	RequestShutdown() error
}

// lifecycleConflict 将并发生命周期冲突映射为不含 affected 数组的 409 Conflict 响应。
type lifecycleConflict struct{ error }

// Unwrap 保留冲突的原始前置条件错误，HTTP 层仍按冲突类型返回 409。
func (e *lifecycleConflict) Unwrap() error { return e.error }

// coreLifecycleState 用单一互斥锁统一管理 Core 生命周期动作与组件管理操作的双向准入。
// 任一组件管理任务或目录变更执行期间禁止启动 Core 重启/停机/自更新，反之亦然。
type coreLifecycleState struct {
	mu           sync.Mutex       // 保护动作、组件操作计数与更新快照；网络和文件操作在锁外执行。
	activeAction string           // 空串表示空闲；重启交接成功后保持占用直到进程退出。
	activeWork   int              // 可嵌套的组件管理操作计数，每个释放函数只归还一次。
	status       CoreUpdateStatus // 最近一次更新的快照，查询方只取得副本。
}

// snapshot 在锁内复制升级状态，并补齐缺省状态与当前版本。
func (c *coreLifecycleState) snapshot(currentVersion string) CoreUpdateStatus {
	c.mu.Lock()
	defer c.mu.Unlock()
	status := c.status
	if status.State == "" {
		status.State = CoreUpdateIdle
	}
	if status.CurrentVersion == "" {
		status.CurrentVersion = currentVersion
	}
	return status
}

// tryAcquireLifecycle 在无其他生命周期操作或管理工作时占用 Core 生命周期操作权。
func (c *coreLifecycleState) tryAcquireLifecycle(action string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.activeAction != "" {
		return &lifecycleConflict{precondition(fmt.Sprintf("Core lifecycle operation %q is already in progress", c.activeAction))}
	}
	if c.activeWork > 0 {
		return &lifecycleConflict{precondition("component management task is currently in progress")}
	}
	c.activeAction = action
	return nil
}

// tryBeginWork 登记管理工作并返回释放函数，Core 正处理生命周期操作时拒绝登记。
func (c *coreLifecycleState) tryBeginWork() (func(), error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.activeAction != "" {
		return nil, &lifecycleConflict{precondition(fmt.Sprintf("Core lifecycle operation %q is already in progress", c.activeAction))}
	}
	c.activeWork++
	var once sync.Once
	return func() {
		// 嵌套管理路径可能共用清理入口，计数只随首次释放递减。
		once.Do(func() {
			c.mu.Lock()
			c.activeWork--
			c.mu.Unlock()
		})
	}, nil
}

// release 在传入操作与当前持有者一致时归还 Core 生命周期操作权。
func (c *coreLifecycleState) release(action string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.activeAction == action {
		c.activeAction = ""
	}
}

// setUpdateStatus 在锁内替换整个 Core 升级状态。
func (c *coreLifecycleState) setUpdateStatus(status CoreUpdateStatus) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.status = status
}

// updateProgress 在锁内更新已下载字节数，保留其余升级状态字段。
func (c *coreLifecycleState) updateProgress(downloaded int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.status.DownloadedBytes = downloaded
}

// coreLifecycleRoutes 注册 Core 重启、停机和升级的管理入口与状态查询。
func (s *Service) coreLifecycleRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET "+adminapi.Prefix+"/core/lifecycle", s.handleCoreLifecycle)
	mux.HandleFunc("POST "+adminapi.Prefix+"/core/lifecycle/restart", s.handleCoreRestart)
	mux.HandleFunc("POST "+adminapi.Prefix+"/core/lifecycle/shutdown", s.handleCoreShutdown)
	mux.HandleFunc("GET "+adminapi.Prefix+"/core/update/status", s.handleCoreUpdateStatus)
	mux.HandleFunc("POST "+adminapi.Prefix+"/core/update/apply", s.handleCoreUpdateApply)
}

// handleCoreLifecycle 返回 Core 当前环境与可用的生命周期操作。
func (s *Service) handleCoreLifecycle(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	respond(w, s.coreLifecycleCapabilities(), nil)
}

// handleCoreRestart 校验重启请求并独占生命周期操作，响应接纳后触发 Core 重启。
func (s *Service) handleCoreRestart(w http.ResponseWriter, r *http.Request) {
	// 1. 核对重启请求与环境能力，通过后独占 Core 生命周期操作。
	var request struct{}
	if err := decodeOptional(r, &request); err != nil {
		respond(w, nil, err)
		return
	}
	if s.opt.CoreLifecycle == nil {
		respond(w, nil, precondition("Core lifecycle controller is not configured"))
		return
	}
	capabilities := s.coreLifecycleCapabilities()
	if !capabilities.CanRestart {
		respond(w, nil, precondition("Core restart is unavailable in this environment"))
		return
	}

	if err := s.acquireCoreLifecycle("restart"); err != nil {
		respond(w, nil, err)
		return
	}

	// 2. 返回 202。有启动时间时一并返回，供客户端识别重启后的进程。
	_, _, startedAt := s.opt.CoreInfo()
	previousStartedAt := ""
	if !startedAt.IsZero() {
		previousStartedAt = startedAt.UTC().Format(time.RFC3339)
	}
	respondAccepted(w, struct {
		Status            string `json:"status"`
		PreviousStartedAt string `json:"previous_started_at,omitempty"`
	}{
		Status:            "restarting",
		PreviousStartedAt: previousStartedAt,
	})

	// 3. 写入 202 后留出响应读取时间，再向主循环请求重启。
	go func() {
		time.Sleep(coreLifecycleResponseGrace)
		if err := s.opt.CoreLifecycle.RequestRestart(); err != nil {
			slog.Error(fmt.Sprintf("Failed to trigger Core restart: %v", err), "error", err)
			s.lifecycle.release("restart")
		}
	}()
}

// handleCoreShutdown 校验停机确认并独占生命周期操作，响应接纳后触发 Core 停机。
func (s *Service) handleCoreShutdown(w http.ResponseWriter, r *http.Request) {
	// 1. 核对停机确认与环境能力，通过后独占 Core 生命周期操作。
	var request struct {
		Confirm bool `json:"confirm"`
	}
	if err := decode(r, &request); err != nil {
		respond(w, nil, err)
		return
	}
	if !request.Confirm {
		respond(w, nil, invalid("shutdown requires confirm: true"))
		return
	}
	if s.opt.CoreLifecycle == nil {
		respond(w, nil, precondition("Core lifecycle controller is not configured"))
		return
	}
	capabilities := s.coreLifecycleCapabilities()
	if !capabilities.CanShutdown {
		respond(w, nil, precondition("Core shutdown is unavailable in this environment"))
		return
	}

	if err := s.acquireCoreLifecycle("shutdown"); err != nil {
		respond(w, nil, err)
		return
	}

	// 2. 返回 202 后留出响应读取时间，再请求停机；提交请求失败时释放操作权。
	respondAccepted(w, struct {
		Status string `json:"status"`
	}{Status: "shutting_down"})

	go func() {
		time.Sleep(coreLifecycleResponseGrace)
		if err := s.opt.CoreLifecycle.RequestShutdown(); err != nil {
			slog.Error(fmt.Sprintf("Failed to trigger Core shutdown: %v", err), "error", err)
			s.lifecycle.release("shutdown")
		}
	}()
}

// acquireCoreLifecycle 尝试为指定管理操作取得 Core 生命周期操作权。
func (s *Service) acquireCoreLifecycle(action string) error {
	return s.lifecycle.tryAcquireLifecycle(action)
}

// coreLifecycleCapabilities 根据部署环境、运行入口和版本判断可用的生命周期操作。
func (s *Service) coreLifecycleCapabilities() CoreLifecycleCapabilities {
	// 1. 采集部署环境、控制器能力和运行版本，确定当前入口可执行的生命周期操作。
	environment := detectCoreEnvironment()
	executablePath := ""
	developmentMode := false
	canRestart := false
	if s.opt.CoreLifecycle != nil {
		executablePath = s.opt.CoreLifecycle.ExecutablePath()
		developmentMode = s.opt.CoreLifecycle.DevelopmentMode()
		canRestart = s.opt.CoreLifecycle.CanRestart() && executablePath != ""
	}
	version := ""
	if s.opt.CoreInfo != nil {
		version, _, _ = s.opt.CoreInfo()
	}

	capabilities := CoreLifecycleCapabilities{
		Environment:    environment,
		ExecutablePath: executablePath,
		CanRestart:     canRestart,
		CanShutdown:    s.opt.CoreLifecycle != nil,
		CanSelfUpdate:  true,
	}

	// 2. 按部署限制和入口能力判断自更新资格，返回首个不满足的原因。
	switch {
	case s.opt.CoreLifecycle == nil:
		capabilities.CanSelfUpdate = false
		capabilities.UnavailableReason = "Core lifecycle controller is not configured"
	case environment == CoreEnvironmentContainer:
		capabilities.CanSelfUpdate = false
		capabilities.UnavailableReason = "self-update is disabled inside a container; update the container image instead"
	case runtime.GOOS == "windows":
		capabilities.CanSelfUpdate = false
		capabilities.UnavailableReason = windowsSelfUpdateUnavailable
	case developmentMode || isDevelopmentBuildVersion(version):
		capabilities.CanSelfUpdate = false
		capabilities.UnavailableReason = "self-update is disabled for development builds or development component mode"
	case !canRestart:
		capabilities.CanSelfUpdate = false
		capabilities.UnavailableReason = "Core restart is not supported by the current host entry point"
	case executablePath == "":
		capabilities.CanSelfUpdate = false
		capabilities.UnavailableReason = "Core executable path could not be resolved"
	case !isDirectoryWritable(filepath.Dir(executablePath)):
		capabilities.CanSelfUpdate = false
		capabilities.UnavailableReason = "executable directory is not writable by the current user"
	}
	return capabilities
}

// detectCoreEnvironment 根据运行环境标识区分容器、服务和独立 Core。
func detectCoreEnvironment() string {
	if os.Getenv("ALONABOT_CONTAINER") == "1" {
		return CoreEnvironmentContainer
	}
	if _, err := os.Stat("/.dockerenv"); err == nil {
		return CoreEnvironmentContainer
	}
	if os.Getenv("INVOCATION_ID") != "" {
		return CoreEnvironmentManaged
	}
	if serviceName := os.Getenv("XPC_SERVICE_NAME"); serviceName != "" && serviceName != "0" {
		return CoreEnvironmentManaged
	}
	return CoreEnvironmentNative
}

// isDevelopmentBuildVersion 判断构建版本是否属于开发构建，供生命周期能力判断。
func isDevelopmentBuildVersion(rawVersion string) bool {
	trimmed := strings.TrimPrefix(strings.TrimSpace(rawVersion), "v")
	if trimmed == "" || trimmed == "dev" || trimmed == "(devel)" {
		return true
	}
	if !manifest.ValidVersion(trimmed) {
		return true
	}
	// Go 模块伪版本（含 +dirty 或 0.0.0-YYYYMMDD...）视为开发构建，禁止自更新覆盖。
	if strings.Contains(trimmed, "+dirty") {
		return true
	}
	return false
}

// isDirectoryWritable 通过在目标目录内创建并立即删除临时探测文件，跨平台核对实际写权限。
func isDirectoryWritable(directory string) bool {
	if directory == "" {
		return false
	}
	probe, err := os.CreateTemp(directory, ".alonabot-writable-*")
	if err != nil {
		return false
	}
	name := probe.Name()
	closeErr := probe.Close()
	removeErr := os.Remove(name)
	return closeErr == nil && removeErr == nil
}

// decodeOptional 允许空请求体或单个严格 JSON 对象，兼容无字段 POST 端点。
func decodeOptional(r *http.Request, target any) error {
	if r.Body == nil {
		return nil
	}
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		if errors.Is(err, io.EOF) {
			return nil
		}
		return invalid("invalid request JSON: " + err.Error())
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return invalid("request must contain one JSON object")
	}
	return nil
}

// respondAccepted 写出已接纳的 JSON 响应，支持时立即刷新到客户端。
func respondAccepted(w http.ResponseWriter, result any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	if err := json.NewEncoder(w).Encode(result); err != nil {
		slog.Error(fmt.Sprintf("Failed to write the accepted management response: %v", err), "error", err)
	}
	if flusher, ok := w.(http.Flusher); ok {
		flusher.Flush()
	}
}

// coreBackgroundContext 创建独立于 HTTP 请求的后台上下文，Core 停机时取消。
func (s *Service) coreBackgroundContext() (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(context.Background())
	if s.opt.Stopping != nil {
		go func() { // 停机取消后台请求，正常结束则由 ctx.Done 归还这个观察者。
			select {
			case <-s.opt.Stopping:
				cancel()
			case <-ctx.Done():
			}
		}()
	}
	return ctx, cancel
}
