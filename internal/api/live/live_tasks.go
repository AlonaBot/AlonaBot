// Package live 提供在途任务的管理入口。
package live

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/AlonaBot/AlonaBot/contracts/execution"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	input "github.com/AlonaBot/AlonaBot/internal/api/internal/request"
	"github.com/AlonaBot/AlonaBot/internal/api/internal/response"
	"github.com/AlonaBot/AlonaBot/internal/core/diagnostics"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/core/tool"
	"github.com/AlonaBot/AlonaBot/internal/shared/adminapi"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
	"google.golang.org/protobuf/proto"
)

const (
	adminOperator   = "admin"
	executionSchema = "github.com/AlonaBot/AlonaBot/contracts/execution."
)

type liveTasksResponse struct {
	AgentOnline   bool                       `json:"agent_online"`
	Tasks         []execution.LiveTask       `json:"tasks"`
	Confirmations []tool.PendingConfirmation `json:"confirmations"`
}

type cancelTaskResult struct {
	RunID       string `json:"run_id"`
	Status      string `json:"status"`
	Detail      string `json:"detail"`
	Operator    string `json:"operator"`
	HandledAtMS int64  `json:"handled_at_ms"`
}

// Register 注册实时任务查询、取消和确认管理接口。
func (s *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET "+adminapi.Prefix+"/execution/tasks", s.listLiveTasks)
	mux.HandleFunc("POST "+adminapi.Prefix+"/execution/tasks/{run_id}/cancel", s.cancelLiveTask)
	mux.HandleFunc("POST "+adminapi.Prefix+"/execution/confirmations/{id}", s.decideLiveConfirmation)
}

// activeAgent 定位当前已安装且在线的任意 RoleAgent 组件及其活跃 Session。
func (s *Handler) activeAgent(ctx context.Context) (router.Caller, bool, error) {
	installs, err := s.Store.Component.Installs(ctx)
	if err != nil {
		return router.Caller{}, false, err
	}
	for _, in := range installs {
		if in.Role != component.RoleAgent || in.Uninstalled {
			continue
		}
		if caller, ok := s.Router.Caller(in.PluginID); ok {
			return caller, true, nil
		}
	}
	return router.Caller{}, false, nil
}

// listLiveTasks 在 Agent 离线或缺少服务时仍返回 Core 待确认项。
func (s *Handler) listLiveTasks(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	result := liveTasksResponse{Tasks: []execution.LiveTask{}}
	caller, ok, err := s.activeAgent(ctx)
	if err != nil {
		slog.Error("Core could not resolve the active agent", "error", diagnostics.RedactCredentials(err.Error()))
		writeLiveTaskError(w, http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE", "could not query live tasks")
		return
	}
	if ok {
		tasks, err := s.queryLiveTasks(ctx, caller)
		if err == nil {
			result.AgentOnline = true
			if tasks != nil {
				result.Tasks = tasks
			}
		} else if code := wire.CodeOf(err); code != pb.ErrorCode_ERROR_CODE_NOT_FOUND && code != pb.ErrorCode_ERROR_CODE_UNAVAILABLE && code != pb.ErrorCode_ERROR_CODE_UNSUPPORTED {
			slog.Error(fmt.Sprintf("Core could not query live tasks from %s: %s", caller.PluginID, diagnostics.RedactCredentials(err.Error())), "plugin_id", caller.PluginID, "error", diagnostics.RedactCredentials(err.Error()))
			writeLiveTaskError(w, http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE", "could not query live tasks")
			return
		}
	}
	result.Confirmations = s.Tools.PendingConfirmations()
	response.Respond(w, result, nil)
}

// queryLiveTasks 从指定 Session 读取任务快照，并按已保存的执行事件补上追踪编号；追踪不可用时仍返回任务。
func (s *Handler) queryLiveTasks(ctx context.Context, caller router.Caller) ([]execution.LiveTask, error) {
	var response execution.LiveTasksResponse
	err := s.callAgent(ctx, caller, execution.LiveTasksService, execution.LiveTasksRequest{}, &response, "LiveTasksRequest", "LiveTasksResponse")
	tasks := response.Tasks
	if err != nil || s.Trace == nil || len(tasks) == 0 {
		return tasks, err
	}
	runs, since := make([]string, len(tasks)), tasks[0].StartedAtMS
	for i, task := range tasks {
		runs[i], since = task.RunID, min(since, task.StartedAtMS)
	}
	traces, err := s.Trace.RunTraces(ctx, runs, since)
	if err != nil {
		slog.Warn("Core could not associate live tasks with their traces", "error", diagnostics.RedactCredentials(err.Error()))
		return tasks, nil
	}
	for i := range tasks {
		tasks[i].TraceID = traces[tasks[i].RunID]
	}
	return tasks, nil
}

// cancelLiveTask 固定一次 Session，先关联追踪，再取消并审计所有结果。
func (s *Handler) cancelLiveTask(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	runID := r.PathValue("run_id")
	result := cancelTaskResult{RunID: runID, Operator: adminOperator, Status: "unavailable"}
	var trace string
	defer func() {
		slog.Info(fmt.Sprintf("Admin cancellation of run %q: %s", diagnostics.RedactCredentials(runID), result.Status), "operator", adminOperator, "action", "cancel_task", "run_id", diagnostics.RedactCredentials(runID), "status", result.Status, "handled_at_ms", result.HandledAtMS)
		s.recordAuditEvent(ctx, runID, trace, "run", result.Status, result.HandledAtMS)
	}()
	if strings.TrimSpace(runID) == "" {
		result.Status = "invalid_argument"
		result.HandledAtMS = time.Now().UnixMilli()
		response.Respond(w, nil, problem.Invalid("run_id is required"))
		return
	}
	caller, ok, err := s.activeAgent(ctx)
	if err != nil {
		result.HandledAtMS = time.Now().UnixMilli()
		slog.Error("Core could not resolve the active agent", "error", diagnostics.RedactCredentials(err.Error()))
		writeLiveTaskError(w, http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE", "agent is unavailable")
		return
	}
	if !ok {
		result.HandledAtMS = time.Now().UnixMilli()
		writeLiveTaskError(w, http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE", "agent is offline")
		return
	}

	// 仅追踪可用时查询关联，查询失败仍允许同一 Session 处理取消。
	if s.Trace != nil {
		tasks, err := s.queryLiveTasks(ctx, caller)
		if err != nil {
			slog.Warn("Core could not associate the cancellation with a trace", "error", diagnostics.RedactCredentials(err.Error()))
		} else {
			for _, task := range tasks {
				if task.RunID == runID {
					trace = task.TraceID
					break
				}
			}
		}
	}

	var receipt execution.CancelTaskResponse
	err = s.callAgent(ctx, caller, execution.CancelTaskService, execution.CancelTaskRequest{RunID: runID, Operator: adminOperator}, &receipt, "CancelTaskRequest", "CancelTaskResponse")
	result.HandledAtMS = time.Now().UnixMilli()
	if err != nil {
		slog.Error(fmt.Sprintf("Core could not cancel run %q: %s", diagnostics.RedactCredentials(runID), diagnostics.RedactCredentials(err.Error())), "error", diagnostics.RedactCredentials(err.Error()))
		writeLiveTaskError(w, http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE", "agent cancellation service is unavailable")
		return
	}
	result.Detail = diagnostics.RedactCredentials(receipt.Detail)
	switch receipt.Status {
	case "not_found":
		result.Status = receipt.Status
		writeLiveTaskError(w, http.StatusNotFound, "NOT_FOUND", result.Detail)
	case "canceled", "already_finished":
		result.Status = receipt.Status
		response.Respond(w, result, nil)
	default:
		writeLiveTaskError(w, http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE", "invalid cancellation status")
	}
}

// callAgent 按 SDK 注册的服务信封调用固定代次，在派发前复核角色和活跃绑定。
func (s *Handler) callAgent(ctx context.Context, caller router.Caller, target string, request, response any, requestName, responseName string) error {
	body, err := json.Marshal(request)
	if err != nil {
		return err
	}
	invocation := &pb.ServiceInvocation{
		RouteId: "svc." + target, Encoding: pb.PayloadEncoding_PAYLOAD_ENCODING_JSON,
		SchemaId: executionSchema + requestName, SchemaVersion: execution.SchemaVersion, Payload: body,
	}
	encoded, err := proto.Marshal(invocation)
	if err != nil {
		return err
	}

	install, err := s.Store.Component.GetInstall(ctx, caller.PluginID)
	if err != nil {
		return err
	}
	plugin, ok := s.Router.PluginFor(caller)
	if install.Role != component.RoleAgent || install.Uninstalled || !ok || !plugin.Activated() {
		return &wire.CallError{ErrorInfo: &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_UNAVAILABLE, SafeMessage: "agent session is unavailable"}}
	}
	result, err := plugin.Call(ctx, wire.Request{Target: invocation.RouteId, Payload: wire.Payload{
		Encoding: pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF, SchemaID: validate.SchemaID(invocation),
		SchemaVersion: execution.SchemaVersion, Bytes: encoded,
	}})
	if err != nil {
		return err
	}
	if result.Err != nil {
		return &wire.CallError{ErrorInfo: result.Err}
	}
	if result.Payload.Encoding != pb.PayloadEncoding_PAYLOAD_ENCODING_JSON || result.Payload.SchemaID != executionSchema+responseName || result.Payload.SchemaVersion != execution.SchemaVersion {
		return errors.New("invalid agent response metadata")
	}
	return json.Unmarshal(result.Payload.Bytes, response)
}

// decideLiveConfirmation 通过管理端批准或拒绝一条 Core 工具确认。
func (s *Handler) decideLiveConfirmation(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var request struct {
		Decision string `json:"decision"`
	}
	if err := response.Decode(r, &request); err != nil {
		response.Respond(w, nil, err)
		return
	}
	if request.Decision != "allow" && request.Decision != "deny" {
		response.Respond(w, nil, problem.Invalid("decision must be allow or deny"))
		return
	}
	result, err := s.Tools.DecideConfirmation(r.Context(), id, request.Decision == "allow", adminOperator)
	if errors.Is(err, tool.ErrConfirmationGone) {
		writeLiveTaskError(w, http.StatusConflict, "CONFIRMATION_GONE", err.Error())
		return
	}
	if err != nil {
		response.Respond(w, nil, err)
		return
	}
	slog.Info(fmt.Sprintf("Admin chose %s for tool confirmation %s (%s)", result.Decision, result.ID, result.Status), "operator", result.Operator, "action", "confirm_"+result.Decision, "target_id", result.ID, "result", result.Status, "handled_at_ms", result.HandledAtMS)
	s.recordAuditEvent(r.Context(), result.ID, result.TraceID, "confirmation", result.Status, result.HandledAtMS)
	response.Respond(w, result, nil)
}

// recordAuditEvent 对管理事件应用与 Agent 上报相同的校验和采集策略。
func (s *Handler) recordAuditEvent(ctx context.Context, id, trace, stage, status string, handled int64) {
	if s.Trace == nil || trace == "" {
		return
	}
	report := execution.Report{
		ID: rand.Text(), RunID: id, Stage: stage, Name: adminOperator, Status: status, StartedAtMS: handled,
		Body: &execution.Body{Result: "operator=" + adminOperator + "; result=" + status},
	}
	normalized, err := input.TraceID(trace)
	if err != nil || !diagnostics.ValidExecution(report) || diagnostics.RedactCredentials(id) != id {
		slog.Warn("Core rejected invalid management audit metadata")
		return
	}
	diagnostics.FilterExecution(&report, s.Settings.ExecutionCapture())
	if err := s.Trace.RecordExecution(context.WithoutCancel(ctx), normalized, report); err != nil {
		slog.Warn("Core could not record the management audit event", "error", err)
	}
}

// writeLiveTaskError 返回实时任务专用错误码和安全说明。
func writeLiveTaskError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(response.ErrorBody{Code: code, Message: message}); err != nil {
		slog.Error("Core could not write the task management error", "error", err)
	}
}
