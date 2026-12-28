// Package system 提供 Core 状态、更新与停机的管理入口。
package system

import (
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	"github.com/AlonaBot/AlonaBot/internal/api/internal/response"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
	"github.com/AlonaBot/AlonaBot/internal/core/selfupdate"
	"github.com/AlonaBot/AlonaBot/internal/shared/adminapi"
)

const (
	// CoreEnvironmentNative 标识直接启动的宿主机进程。
	CoreEnvironmentNative = "native"
	// CoreEnvironmentContainer 标识由容器运行时启动的进程。
	CoreEnvironmentContainer = "container"
	// CoreEnvironmentManaged 标识由 systemd 或 launchd 托管的进程。
	CoreEnvironmentManaged = "managed"
)

const coreLifecycleResponseGrace = 50 * time.Millisecond

// CoreLifecycleCapabilities 描述当前 Core 实例支持的生命周期操作与自更新可用性。
type CoreLifecycleCapabilities struct {
	Environment       string `json:"environment"`
	ExecutablePath    string `json:"executable_path"`
	CanRestart        bool   `json:"can_restart"`
	CanShutdown       bool   `json:"can_shutdown"`
	CanSelfUpdate     bool   `json:"can_self_update"`
	UnavailableReason string `json:"unavailable_reason"` // 自更新不可用的原因；可用时为空。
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

// RegisterLifecycle 注册 Core 重启、停机和升级的管理入口与状态查询。
func (s *Handler) RegisterLifecycle(mux *http.ServeMux) {
	mux.HandleFunc("GET "+adminapi.Prefix+"/core/lifecycle", s.handleCoreLifecycle)
	mux.HandleFunc("POST "+adminapi.Prefix+"/core/lifecycle/restart", s.handleCoreRestart)
	mux.HandleFunc("POST "+adminapi.Prefix+"/core/lifecycle/shutdown", s.handleCoreShutdown)
	mux.HandleFunc("GET "+adminapi.Prefix+"/core/update/status", s.handleCoreUpdateStatus)
	mux.HandleFunc("POST "+adminapi.Prefix+"/core/update/apply", s.handleCoreUpdateApply)
}

// handleCoreLifecycle 返回 Core 当前环境与可用的生命周期操作。
func (s *Handler) handleCoreLifecycle(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	response.Respond(w, s.coreLifecycleCapabilities(), nil)
}

// handleCoreRestart 校验重启请求并独占生命周期操作，响应接纳后触发 Core 重启。
func (s *Handler) handleCoreRestart(w http.ResponseWriter, r *http.Request) {
	// 1. 核对重启请求与环境能力，通过后独占 Core 生命周期操作。
	var request struct{}
	if err := response.DecodeOptional(r, &request); err != nil {
		response.Respond(w, nil, err)
		return
	}
	if s.Host == nil {
		response.Respond(w, nil, problem.Precondition("Core lifecycle controller is not configured"))
		return
	}
	capabilities := s.coreLifecycleCapabilities()
	if !capabilities.CanRestart {
		response.Respond(w, nil, problem.Precondition("Core restart is unavailable in this environment"))
		return
	}

	if err := s.Gate.TryAcquireLifecycle("restart"); err != nil {
		response.Respond(w, nil, err)
		return
	}

	// 2. 返回 202。有启动时间时一并返回，供客户端识别重启后的进程。
	_, _, startedAt := s.CoreInfo()
	previousStartedAt := ""
	if !startedAt.IsZero() {
		previousStartedAt = startedAt.UTC().Format(time.RFC3339)
	}
	response.RespondAccepted(w, struct {
		Status            string `json:"status"`
		PreviousStartedAt string `json:"previous_started_at,omitempty"`
	}{
		Status:            "restarting",
		PreviousStartedAt: previousStartedAt,
	})

	// 3. 写入 202 后留出响应读取时间，再向主循环请求重启。
	go func() {
		time.Sleep(coreLifecycleResponseGrace)
		if err := s.Host.RequestRestart(); err != nil {
			slog.Error(fmt.Sprintf("Failed to trigger Core restart: %v", err), "error", err)
			s.Gate.Release("restart")
		}
	}()
}

// handleCoreShutdown 校验停机确认并独占生命周期操作，响应接纳后触发 Core 停机。
func (s *Handler) handleCoreShutdown(w http.ResponseWriter, r *http.Request) {
	// 1. 核对停机确认与环境能力，通过后独占 Core 生命周期操作。
	var request struct {
		Confirm bool `json:"confirm"`
	}
	if err := response.Decode(r, &request); err != nil {
		response.Respond(w, nil, err)
		return
	}
	if !request.Confirm {
		response.Respond(w, nil, problem.Invalid("shutdown requires confirm: true"))
		return
	}
	if s.Host == nil {
		response.Respond(w, nil, problem.Precondition("Core lifecycle controller is not configured"))
		return
	}
	capabilities := s.coreLifecycleCapabilities()
	if !capabilities.CanShutdown {
		response.Respond(w, nil, problem.Precondition("Core shutdown is unavailable in this environment"))
		return
	}

	if err := s.Gate.TryAcquireLifecycle("shutdown"); err != nil {
		response.Respond(w, nil, err)
		return
	}

	// 2. 返回 202 后留出响应读取时间，再请求停机；提交请求失败时释放操作权。
	response.RespondAccepted(w, struct {
		Status string `json:"status"`
	}{Status: "shutting_down"})

	go func() {
		time.Sleep(coreLifecycleResponseGrace)
		if err := s.Host.RequestShutdown(); err != nil {
			slog.Error(fmt.Sprintf("Failed to trigger Core shutdown: %v", err), "error", err)
			s.Gate.Release("shutdown")
		}
	}()
}

// coreLifecycleCapabilities 根据部署环境、运行入口和版本判断可用的生命周期操作。
func (s *Handler) coreLifecycleCapabilities() CoreLifecycleCapabilities {
	// 1. 采集部署环境、控制器能力和运行版本，确定当前入口可执行的生命周期操作。
	environment := detectCoreEnvironment()
	executablePath := ""
	developmentMode := false
	canRestart := false
	if s.Host != nil {
		executablePath = s.Host.ExecutablePath()
		developmentMode = s.Host.DevelopmentMode()
		canRestart = s.Host.CanRestart() && executablePath != ""
	}
	version := ""
	if s.CoreInfo != nil {
		version, _, _ = s.CoreInfo()
	}

	capabilities := CoreLifecycleCapabilities{
		Environment:    environment,
		ExecutablePath: executablePath,
		CanRestart:     canRestart,
		CanShutdown:    s.Host != nil,
		CanSelfUpdate:  true,
	}

	// 2. 按部署限制和入口能力判断自更新资格，返回首个不满足的原因。
	switch {
	case s.Host == nil:
		capabilities.CanSelfUpdate = false
		capabilities.UnavailableReason = "Core lifecycle controller is not configured"
	case environment == CoreEnvironmentContainer:
		capabilities.CanSelfUpdate = false
		capabilities.UnavailableReason = "self-update is disabled inside a container; update the container image instead"
	case runtime.GOOS == "windows":
		capabilities.CanSelfUpdate = false
		capabilities.UnavailableReason = selfupdate.WindowsUnavailable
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
