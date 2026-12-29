// Package live 提供在途任务的管理入口。
package live

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"github.com/AlonaBot/AlonaBot/internal/api/internal/response"
	coreexec "github.com/AlonaBot/AlonaBot/internal/core/execution"
	"github.com/AlonaBot/AlonaBot/internal/core/tool"
	"github.com/AlonaBot/AlonaBot/internal/shared/httpapi"
)

// Register 注册实时任务查询、取消和确认管理接口。
func (s *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET "+httpapi.Prefix+"/execution/tasks", s.listLiveTasks)
	mux.HandleFunc("POST "+httpapi.Prefix+"/execution/tasks/{run_id}/cancel", s.cancelLiveTask)
	mux.HandleFunc("POST "+httpapi.Prefix+"/execution/confirmations/{id}", s.decideLiveConfirmation)
}

// listLiveTasks 在 Agent 离线或缺少服务时仍返回 Core 待确认项。
func (s *Handler) listLiveTasks(w http.ResponseWriter, r *http.Request) {
	result, err := s.Service.ListTasks(r.Context())
	if err != nil {
		writeLiveError(w, err)
		return
	}
	response.Respond(w, result, nil)
}

// cancelLiveTask 转发管理端取消请求并返回处理结果。
func (s *Handler) cancelLiveTask(w http.ResponseWriter, r *http.Request) {
	result, err := s.Service.CancelTask(r.Context(), r.PathValue("run_id"))
	if err != nil {
		writeLiveError(w, err)
		return
	}
	response.Respond(w, result, nil)
}

// decideLiveConfirmation 通过管理端批准或拒绝一条 Core 工具确认。
func (s *Handler) decideLiveConfirmation(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Decision string `json:"decision"`
	}
	if err := response.Decode(r, &request); err != nil {
		response.Respond(w, nil, err)
		return
	}
	result, err := s.Service.DecideConfirmation(r.Context(), r.PathValue("id"), request.Decision)
	if err != nil {
		writeLiveError(w, err)
		return
	}
	response.Respond(w, result, nil)
}

// writeLiveError 将领域错误映射为实时任务专用错误码或标准管理响应。
func writeLiveError(w http.ResponseWriter, err error) {
	var failure *coreexec.Failure
	if errors.As(err, &failure) {
		switch {
		case errors.Is(failure, coreexec.ErrUnavailable):
			writeLiveTaskError(w, http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE", failure.Message)
			return
		case errors.Is(failure, coreexec.ErrNotFound):
			writeLiveTaskError(w, http.StatusNotFound, "NOT_FOUND", failure.Message)
			return
		}
	}
	if errors.Is(err, tool.ErrConfirmationGone) {
		writeLiveTaskError(w, http.StatusConflict, "CONFIRMATION_GONE", err.Error())
		return
	}
	response.Respond(w, nil, err)
}

// writeLiveTaskError 返回实时任务专用错误码和安全说明。
func writeLiveTaskError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(response.ErrorBody{Code: code, Message: message}); err != nil {
		slog.Error("Core could not write the task management error", "error", err)
	}
}
