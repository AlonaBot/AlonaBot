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
)

// Core 运行形态取值。
const (
	CoreEnvironmentNative    = "native"
	CoreEnvironmentContainer = "container"
	CoreEnvironmentManaged   = "managed"
)

// CoreUpdateState 表示 Core 自更新流水线的当前阶段。
type CoreUpdateState string

// Core 自更新状态机的合法阶段。
const (
	CoreUpdateIdle        CoreUpdateState = "idle"
	CoreUpdateChecking    CoreUpdateState = "checking"
	CoreUpdateDownloading CoreUpdateState = "downloading"
	CoreUpdateVerifying   CoreUpdateState = "verifying"
	CoreUpdateApplying    CoreUpdateState = "applying"
	CoreUpdateRestarting  CoreUpdateState = "restarting"
	CoreUpdateFailed      CoreUpdateState = "failed"
)

// CoreLifecycleCapabilities 描述当前 Core 实例支持的生命周期操作与自更新可用性。
type CoreLifecycleCapabilities struct {
	Environment       string `json:"environment"`
	ExecutablePath    string `json:"executable_path"`
	CanRestart        bool   `json:"can_restart"`
	CanShutdown       bool   `json:"can_shutdown"`
	CanSelfUpdate     bool   `json:"can_self_update"`
	UnavailableReason string `json:"unavailable_reason"`
}

// CoreUpdateStatus 描述当前或最近一次 Core 自更新的执行状态与下载进度。
type CoreUpdateStatus struct {
	State                CoreUpdateState `json:"state"`
	CurrentVersion       string          `json:"current_version"`
	TargetVersion        string          `json:"target_version"`
	DownloadedBytes      int64           `json:"downloaded_bytes"`
	TotalBytes           int64           `json:"total_bytes"`
	StartedAt            string          `json:"started_at,omitempty"`
	Error                string          `json:"error"`
	AdminAPIMajorWarning string          `json:"admin_api_major_warning,omitempty"`
}

// CoreLifecycle 提供 Core 二进制路径、开发模式标记、重启能力声明及独立的重启/停机触发入口。
type CoreLifecycle interface {
	ExecutablePath() string
	DevelopmentMode() bool
	CanRestart() bool
	RequestRestart() error
	RequestShutdown() error
}

// lifecycleConflict 将并发生命周期冲突映射为不含 affected 数组的 409 Conflict 响应。
type lifecycleConflict struct{ error }

func (e *lifecycleConflict) Unwrap() error { return e.error }

// coreLifecycleState 用单一互斥锁统一管理 Core 生命周期动作与组件管理操作的双向准入。
// 任一组件管理任务或目录变更执行期间禁止启动 Core 重启/停机/自更新，反之亦然。
type coreLifecycleState struct {
	mu           sync.Mutex
	activeAction string
	activeWork   int
	status       CoreUpdateStatus
}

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

func (c *coreLifecycleState) tryBeginWork() (func(), error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.activeAction != "" {
		return nil, &lifecycleConflict{precondition(fmt.Sprintf("Core lifecycle operation %q is already in progress", c.activeAction))}
	}
	c.activeWork++
	var once sync.Once
	return func() {
		once.Do(func() {
			c.mu.Lock()
			c.activeWork--
			c.mu.Unlock()
		})
	}, nil
}

func (c *coreLifecycleState) release(action string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.activeAction == action {
		c.activeAction = ""
	}
}

func (c *coreLifecycleState) setUpdateStatus(status CoreUpdateStatus) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.status = status
}

func (c *coreLifecycleState) updateProgress(downloaded int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.status.DownloadedBytes = downloaded
}

func (s *Service) coreLifecycleRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/core/lifecycle", s.handleCoreLifecycle)
	mux.HandleFunc("POST /api/v1/core/lifecycle/restart", s.handleCoreRestart)
	mux.HandleFunc("POST /api/v1/core/lifecycle/shutdown", s.handleCoreShutdown)
	mux.HandleFunc("GET /api/v1/core/update/status", s.handleCoreUpdateStatus)
	mux.HandleFunc("POST /api/v1/core/update/apply", s.handleCoreUpdateApply)
}

func (s *Service) handleCoreLifecycle(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	respond(w, s.coreLifecycleCapabilities(), nil)
}

func (s *Service) handleCoreRestart(w http.ResponseWriter, r *http.Request) {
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
	// 响应刷出后再把重启请求交给主循环，避免客户端在读取 202 响应体前遇到连接关闭。
	go func() {
		time.Sleep(50 * time.Millisecond)
		if err := s.opt.CoreLifecycle.RequestRestart(); err != nil {
			slog.Error(fmt.Sprintf("Failed to trigger Core restart: %v", err), "error", err)
			s.lifecycle.release("restart")
		}
	}()
}

func (s *Service) handleCoreShutdown(w http.ResponseWriter, r *http.Request) {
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
	respondAccepted(w, struct {
		Status string `json:"status"`
	}{Status: "shutting_down"})
	go func() {
		time.Sleep(50 * time.Millisecond)
		if err := s.opt.CoreLifecycle.RequestShutdown(); err != nil {
			slog.Error(fmt.Sprintf("Failed to trigger Core shutdown: %v", err), "error", err)
			s.lifecycle.release("shutdown")
		}
	}()
}

func (s *Service) acquireCoreLifecycle(action string) error {
	return s.lifecycle.tryAcquireLifecycle(action)
}

func (s *Service) coreLifecycleCapabilities() CoreLifecycleCapabilities {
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

func (s *Service) coreUpdateContext() (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(context.Background())
	if s.opt.Stopping != nil {
		go func() {
			select {
			case <-s.opt.Stopping:
				cancel()
			case <-ctx.Done():
			}
		}()
	}
	return ctx, cancel
}
