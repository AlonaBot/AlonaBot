// Package execution 协调运行中的 Agent 任务查询、取消、工具确认转发与管理审计记录。
package execution

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	contractexec "github.com/AlonaBot/AlonaBot/contracts/execution"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/diagnostics"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/core/tool"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
	"google.golang.org/protobuf/proto"
)

const (
	adminOperator   = "admin"
	executionSchema = "github.com/AlonaBot/AlonaBot/contracts/execution."
)

// ErrUnavailable 表示 Agent 或其任务管理服务当前不可用。
var ErrUnavailable = errors.New("execution service is unavailable")

// ErrNotFound 表示目标运行任务在 Agent 上不存在。
var ErrNotFound = errors.New("execution task not found")

// Failure 表示需要原样返回给调用方的任务管理专用错误类别和安全说明。
type Failure struct {
	Kind    error
	Message string
}

// Error 返回安全的错误说明。
func (e *Failure) Error() string { return e.Message }

// Unwrap 暴露对应的错误类别，供调用方映射外部错误码。
func (e *Failure) Unwrap() error { return e.Kind }

// TraceStore 提供任务关联追踪编号与记录审计事件的持久化入口。
type TraceStore interface {
	RunTraces(ctx context.Context, runs []string, since int64) (map[string]string, error)
	RecordExecution(ctx context.Context, trace string, report contractexec.Report) error
}

// LiveTasks 表示当前在线 Agent 的在途任务快照与 Core 待处理工具确认。
type LiveTasks struct {
	AgentOnline   bool                       `json:"agent_online"`
	Tasks         []contractexec.LiveTask    `json:"tasks"`
	Confirmations []tool.PendingConfirmation `json:"confirmations"`
}

// CancelResult 表示一次管理端任务取消请求的处理结果。
type CancelResult struct {
	RunID       string `json:"run_id"`
	Status      string `json:"status"`
	Detail      string `json:"detail"`
	Operator    string `json:"operator"`
	HandledAtMS int64  `json:"handled_at_ms"`
}

// Service 协调运行中的 Agent 任务查询、取消、审计事件和工具确认。
type Service struct {
	Router   *router.Router
	Settings *settings.File
	Store    *component.Store
	Tools    *tool.Catalog
	Trace    TraceStore
}

// ListTasks 查询在线 Agent 的任务快照并附带 Core 待确认项；Agent 离线或缺少服务时仍返回待确认项。
func (s *Service) ListTasks(ctx context.Context) (LiveTasks, error) {
	result := LiveTasks{Tasks: []contractexec.LiveTask{}}
	caller, ok, err := s.activeAgent(ctx)
	if err != nil {
		slog.Error("Core could not resolve the active agent", "error", diagnostics.RedactCredentials(err.Error()))
		return LiveTasks{}, &Failure{Kind: ErrUnavailable, Message: "could not query live tasks"}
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
			return LiveTasks{}, &Failure{Kind: ErrUnavailable, Message: "could not query live tasks"}
		}
	}
	result.Confirmations = s.Tools.PendingConfirmations()
	return result, nil
}

// CancelTask 固定一次 Agent Session，先尝试关联追踪，再发起取消并审计所有结果。
func (s *Service) CancelTask(ctx context.Context, runID string) (CancelResult, error) {
	result := CancelResult{RunID: runID, Operator: adminOperator, Status: "unavailable"}
	var trace string
	defer func() {
		slog.Info(fmt.Sprintf("Admin cancellation of run %q: %s", diagnostics.RedactCredentials(runID), result.Status), "operator", adminOperator, "action", "cancel_task", "run_id", diagnostics.RedactCredentials(runID), "status", result.Status, "handled_at_ms", result.HandledAtMS)
		s.recordAuditEvent(ctx, runID, trace, "run", result.Status, result.HandledAtMS)
	}()
	if strings.TrimSpace(runID) == "" {
		result.Status = "invalid_argument"
		result.HandledAtMS = time.Now().UnixMilli()
		return CancelResult{}, problem.Invalid("run_id is required")
	}
	caller, ok, err := s.activeAgent(ctx)
	if err != nil {
		result.HandledAtMS = time.Now().UnixMilli()
		slog.Error("Core could not resolve the active agent", "error", diagnostics.RedactCredentials(err.Error()))
		return CancelResult{}, &Failure{Kind: ErrUnavailable, Message: "agent is unavailable"}
	}
	if !ok {
		result.HandledAtMS = time.Now().UnixMilli()
		return CancelResult{}, &Failure{Kind: ErrUnavailable, Message: "agent is offline"}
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

	var receipt contractexec.CancelTaskResponse
	err = s.callAgent(ctx, caller, contractexec.CancelTaskService, contractexec.CancelTaskRequest{RunID: runID, Operator: adminOperator}, &receipt, "CancelTaskRequest", "CancelTaskResponse")
	result.HandledAtMS = time.Now().UnixMilli()
	if err != nil {
		slog.Error(fmt.Sprintf("Core could not cancel run %q: %s", diagnostics.RedactCredentials(runID), diagnostics.RedactCredentials(err.Error())), "error", diagnostics.RedactCredentials(err.Error()))
		return CancelResult{}, &Failure{Kind: ErrUnavailable, Message: "agent cancellation service is unavailable"}
	}
	result.Detail = diagnostics.RedactCredentials(receipt.Detail)
	switch receipt.Status {
	case "not_found":
		result.Status = receipt.Status
		return CancelResult{}, &Failure{Kind: ErrNotFound, Message: result.Detail}
	case "canceled", "already_finished":
		result.Status = receipt.Status
		return result, nil
	default:
		return CancelResult{}, &Failure{Kind: ErrUnavailable, Message: "invalid cancellation status"}
	}
}

// DecideConfirmation 校验决定值并向工具目录提交管理员的工具确认结果，随后记录审计事件。
func (s *Service) DecideConfirmation(ctx context.Context, id, decision string) (tool.ConfirmationDecision, error) {
	if decision != "allow" && decision != "deny" {
		return tool.ConfirmationDecision{}, problem.Invalid("decision must be allow or deny")
	}
	result, err := s.Tools.DecideConfirmation(ctx, id, decision == "allow", adminOperator)
	if err != nil {
		return tool.ConfirmationDecision{}, err
	}
	slog.Info(fmt.Sprintf("Admin chose %s for tool confirmation %s (%s)", result.Decision, result.ID, result.Status), "operator", result.Operator, "action", "confirm_"+result.Decision, "target_id", result.ID, "result", result.Status, "handled_at_ms", result.HandledAtMS)
	s.recordAuditEvent(ctx, result.ID, result.TraceID, "confirmation", result.Status, result.HandledAtMS)
	return result, nil
}

// activeAgent 定位当前已安装且在线的任意 RoleAgent 组件及其活跃 Session。
func (s *Service) activeAgent(ctx context.Context) (router.Caller, bool, error) {
	installs, err := s.Store.Installs(ctx)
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

// queryLiveTasks 从指定 Session 读取任务快照，并按已保存的执行事件补上追踪编号；追踪不可用时仍返回任务。
func (s *Service) queryLiveTasks(ctx context.Context, caller router.Caller) ([]contractexec.LiveTask, error) {
	var response contractexec.LiveTasksResponse
	err := s.callAgent(ctx, caller, contractexec.LiveTasksService, contractexec.LiveTasksRequest{}, &response, "LiveTasksRequest", "LiveTasksResponse")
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

// callAgent 按 SDK 注册的服务信封调用固定代次，在派发前复核角色和活跃绑定。
func (s *Service) callAgent(ctx context.Context, caller router.Caller, target string, request, response any, requestName, responseName string) error {
	body, err := json.Marshal(request)
	if err != nil {
		return err
	}
	invocation := &pb.ServiceInvocation{
		RouteId: "svc." + target, Encoding: pb.PayloadEncoding_PAYLOAD_ENCODING_JSON,
		SchemaId: executionSchema + requestName, SchemaVersion: contractexec.SchemaVersion, Payload: body,
	}
	encoded, err := proto.Marshal(invocation)
	if err != nil {
		return err
	}

	install, err := s.Store.GetInstall(ctx, caller.PluginID)
	if err != nil {
		return err
	}
	plugin, ok := s.Router.PluginFor(caller)
	if install.Role != component.RoleAgent || install.Uninstalled || !ok || !plugin.Activated() {
		return &wire.CallError{ErrorInfo: &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_UNAVAILABLE, SafeMessage: "agent session is unavailable"}}
	}
	result, err := plugin.Call(ctx, wire.Request{Target: invocation.RouteId, Payload: wire.Payload{
		Encoding: pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF, SchemaID: validate.SchemaID(invocation),
		SchemaVersion: contractexec.SchemaVersion, Bytes: encoded,
	}})
	if err != nil {
		return err
	}
	if result.Err != nil {
		return &wire.CallError{ErrorInfo: result.Err}
	}
	if result.Payload.Encoding != pb.PayloadEncoding_PAYLOAD_ENCODING_JSON || result.Payload.SchemaID != executionSchema+responseName || result.Payload.SchemaVersion != contractexec.SchemaVersion {
		return errors.New("invalid agent response metadata")
	}
	return json.Unmarshal(result.Payload.Bytes, response)
}

// recordAuditEvent 对管理事件应用与 Agent 上报相同的校验和采集策略。
func (s *Service) recordAuditEvent(ctx context.Context, id, trace, stage, status string, handled int64) {
	if s.Trace == nil || trace == "" {
		return
	}
	report := contractexec.Report{
		ID: rand.Text(), RunID: id, Stage: stage, Name: adminOperator, Status: status, StartedAtMS: handled,
		Body: &contractexec.Body{Result: "operator=" + adminOperator + "; result=" + status},
	}
	normalized, ok := normalizeTraceID(trace)
	if !ok || !diagnostics.ValidExecution(report) || diagnostics.RedactCredentials(id) != id {
		slog.Warn("Core rejected invalid management audit metadata")
		return
	}
	diagnostics.FilterExecution(&report, s.Settings.ExecutionCapture())
	if err := s.Trace.RecordExecution(context.WithoutCancel(ctx), normalized, report); err != nil {
		slog.Warn("Core could not record the management audit event", "error", err)
	}
}

// normalizeTraceID 规范化 32 位十六进制的追踪标识。
func normalizeTraceID(raw string) (string, bool) {
	if len(raw) == 2*validate.TraceIDLen {
		if _, err := hex.DecodeString(raw); err == nil {
			return strings.ToLower(raw), true
		}
	}
	return "", false
}
