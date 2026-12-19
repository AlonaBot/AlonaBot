package app

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"regexp"

	"github.com/AlonaBot/AlonaBot/contracts/execution"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/diagnostics"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/core/tracing"
	"github.com/AlonaBot/AlonaBot/internal/wire"
)

const (
	officialAgent    = "alonabot-agent-official"
	executionSchema  = "github.com/AlonaBot/AlonaBot/contracts/execution."
	executionVersion = 1
	modelStage       = "model"
)

// recordExecution 仅允许在任的官方 Agent Session 写入，关联身份取自 Core 持有的父调用。
func (a *assembly) recordExecution(ctx context.Context, caller router.Caller, in *wire.Inbound) wire.Response {
	// 1. 核对当前绑定和安装角色，再解码外部载荷。
	denied := wire.Response{Err: &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_PERMISSION_DENIED, SafeMessage: "official agent session required"}}
	current, ok := a.router.Caller(officialAgent)
	if !ok || current != caller {
		return denied
	}
	installed, err := a.store.Component.GetInstall(ctx, officialAgent)
	if err != nil {
		return executionFailure(err)
	}
	if installed.Role != component.RoleAgent || installed.Uninstalled {
		return denied
	}
	// Session 从在途父调用继承 ctx，独立服务调用也由 Broker 附上 Invocation。
	parent, ok := router.ParentInvocation(in)
	if !ok || in.ParentCallID == 0 || wire.TraceID(ctx) == "" {
		return wire.Response{Err: &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, SafeMessage: "active parent invocation required"}}
	}
	p := in.Payload
	var report execution.Report
	if p.Encoding != pb.PayloadEncoding_PAYLOAD_ENCODING_JSON || p.SchemaID != executionSchema+"Report" || p.SchemaVersion != executionVersion || json.Unmarshal(p.Bytes, &report) != nil || !validExecution(report) {
		return wire.Response{Err: &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, SafeMessage: "invalid execution report"}}
	}

	// 2. 先持久化用量，即使文件日志关闭或追踪写入失败也保留请求。
	filterExecution(&report, a.settings.ExecutionCapture())
	if report.Attempt != nil {
		usage := state.ModelUsage{
			ID: report.ID, TraceID: wire.TraceID(ctx), RunID: report.RunID, TurnID: report.TurnID,
			StartedAtMS: report.StartedAtMS, DurationMS: report.DurationMS,
			Status: report.Status, ErrorCode: report.ErrorCode, Attempt: *report.Attempt,
		}

		usage.ProfileID = parent.ProfileID
		usage.InstanceID = parent.DefaultTarget.GetAdapterInstanceId()
		if parent.Event.GetActor() != nil {
			usage.InstanceID = parent.Event.GetActor().GetAdapterInstanceId()
		}
		usage.UserID = parent.Event.GetActor().GetExternalUserId()
		usage.AccountID = parent.DefaultTarget.GetAccountId()
		usage.ChatID = parent.DefaultTarget.GetChatId()
		if len(parent.Chain) > 0 {
			usage.PluginID = parent.Chain[len(parent.Chain)-1]
		}
		if err := a.store.RecordUsage(ctx, usage); err != nil {
			return executionFailure(err)
		}
	}

	// 3. 追踪可用时单独提交详情，重发沿用事件 ID。
	if a.trace.Store != nil {
		if err := a.trace.Store.RecordExecution(ctx, wire.TraceID(ctx), report); err != nil {
			return executionFailure(err)
		}
	}
	return wire.Response{Payload: wire.Payload{Encoding: pb.PayloadEncoding_PAYLOAD_ENCODING_JSON, SchemaID: executionSchema + "Receipt", SchemaVersion: executionVersion, Bytes: []byte("{}")}}
}

// executionFailure 报告 ID 冲突；存储故障保留在 Core，避免向组件暴露数据库细节。
func executionFailure(err error) wire.Response {
	if errors.Is(err, state.ErrUsageConflict) || errors.Is(err, tracing.ErrExecutionConflict) {
		return wire.Response{Err: &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_ALREADY_EXISTS, SafeMessage: err.Error()}}
	}
	slog.Error("Core could not record an agent execution", "error", err)
	return wire.Response{Err: &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_INTERNAL, SafeMessage: "could not record agent execution"}}
}

// validExecution 核对请求与事件的一一对应关系及用量的取值范围，拒绝长期保存的名称中出现凭据。
func validExecution(r execution.Report) bool {
	if _, err := base64.StdEncoding.DecodeString(r.Preview); err != nil {
		return false
	}
	if !machineCode.MatchString(r.Status) || !machineCode.MatchString(r.ID) || !machineCode.MatchString(r.RunID) || r.StartedAtMS <= 0 || r.DurationMS < 0 {
		return false
	}
	for _, value := range []string{r.TurnID, r.ErrorCode} {
		if value != "" && !machineCode.MatchString(value) {
			return false
		}
	}
	names := []string{r.Name}
	if m := r.Attempt; m != nil {
		names = append(names, m.TargetProvider, m.TargetModel, m.Provider, m.Model)
	}
	for _, name := range names {
		if diagnostics.RedactCredentials(name) != name {
			return false
		}
	}
	switch r.Stage {
	case "queue", "context", "tool", "confirmation", "delivery", "run":
		return r.Attempt == nil
	case modelStage:
		m := r.Attempt
		if m == nil || (m.FallbackReason != "" && !machineCode.MatchString(m.FallbackReason)) || (m.KeyID != "" && !keyAlias.MatchString(m.KeyID)) || m.Provider == "" || m.Model == "" || m.TargetProvider == "" || m.TargetModel == "" {
			return false
		}
		for _, v := range []*int{m.InputTokens, m.OutputTokens, m.ReasoningTokens, m.CacheReadTokens, m.CacheWriteTokens} {
			if v != nil && *v < 0 {
				return false
			}
		}
		return (m.FirstDeltaMS == nil || *m.FirstDeltaMS >= 0) && (m.CooldownMS == nil || *m.CooldownMS >= 0)
	}
	return false
}

var machineCode = regexp.MustCompile(`^[a-zA-Z0-9_.:-]+$`)
var keyAlias = regexp.MustCompile(`^key-[0-9]+$`)

// filterExecution 在两处写入前执行同一采集策略；混合快照和错误可能回显任一组正文。
func filterExecution(r *execution.Report, s settings.ExecutionCapture) {
	if !s.Tools {
		r.Preview = ""
	}
	if b := r.Body; b != nil {
		if !s.Context {
			b.Context = ""
		}
		if !s.Response {
			b.Response, b.Reasoning, b.Candidate = "", "", ""
		}
		if !s.Tools {
			b.Arguments, b.Result, b.Delivery, b.Confirmed = "", "", "", ""
		}
		if !s.Context || !s.Response || !s.Tools {
			b.Request, b.Error = "", ""
		}
		if *b == (execution.Body{}) {
			r.Body = nil
			return
		}
		for _, field := range []*string{&b.Context, &b.Request, &b.Response, &b.Reasoning, &b.Candidate, &b.Confirmed, &b.Arguments, &b.Result, &b.Delivery, &b.Error} {
			*field = diagnostics.RedactCredentials(*field)
		}
	}
}
