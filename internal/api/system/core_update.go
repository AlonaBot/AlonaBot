package system

import (
	"net/http"
	"strings"

	"github.com/AlonaBot/AlonaBot/internal/api/internal/response"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
)

// handleCoreUpdateStatus 返回 Core 升级操作状态，并禁止缓存。
func (s *Handler) handleCoreUpdateStatus(w http.ResponseWriter, _ *http.Request) {
	currentVersion := ""
	if s.CoreInfo != nil {
		currentVersion, _, _ = s.CoreInfo()
	}
	w.Header().Set("Cache-Control", "no-store")
	response.Respond(w, s.Gate.UpdateStatus(strings.TrimPrefix(currentVersion, "v")), nil)
}

// handleCoreUpdateApply 校验目标版本并取得操作权，将升级交给后台执行。
func (s *Handler) handleCoreUpdateApply(w http.ResponseWriter, r *http.Request) {
	// 1. 解析升级请求并核对环境是否支持自更新。
	var request struct {
		TargetVersion string `json:"target_version"`
	}
	if err := response.DecodeOptional(r, &request); err != nil {
		response.Respond(w, nil, err)
		return
	}
	capabilities := s.coreLifecycleCapabilities()
	if !capabilities.CanSelfUpdate {
		reason := capabilities.UnavailableReason
		if reason == "" {
			reason = "Core self-update is unavailable in this environment"
		}
		response.Respond(w, nil, problem.Precondition(reason))
		return
	}

	current, _, _ := s.CoreInfo()
	initial, err := s.Updater.Start(current, request.TargetVersion, capabilities.ExecutablePath)
	if err != nil {
		response.Respond(w, nil, err)
		return
	}
	response.RespondAccepted(w, initial)
}
