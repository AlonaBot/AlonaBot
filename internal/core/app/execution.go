package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"

	"github.com/AlonaBot/AlonaBot/contracts/execution"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/diagnostics"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
	"github.com/AlonaBot/AlonaBot/internal/core/state/database"
	"github.com/AlonaBot/AlonaBot/internal/core/tracing"
	coreusage "github.com/AlonaBot/AlonaBot/internal/core/usage"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
)

const (
	executionSchema  = "github.com/AlonaBot/AlonaBot/contracts/execution."
	executionVersion = 1
)

// executionRPC 只读取当前调用身份和采集设置。用量与追踪分别写入，关闭追踪仍记录用量。
type executionRPC struct {
	store   *state.Store
	current func(string) (router.Caller, bool)
	capture func() settings.ExecutionCapture
	trace   *tracing.Store
}

// recordExecution 允许任意在任已安装组件在活跃父调用中按契约上报执行记录和模型用量，关联身份取自 Core 持有的父调用。
func (a *executionRPC) recordExecution(ctx context.Context, caller router.Caller, in *wire.Inbound) wire.Response {
	// 1. 核对当前活跃会话与安装状态，再解码外部载荷。
	parent, denied := a.componentParent(ctx, caller, in)
	if denied != nil {
		return wire.Response{Err: denied}
	}
	p := in.Payload
	var report execution.Report
	if p.Encoding != pb.PayloadEncoding_PAYLOAD_ENCODING_JSON || p.SchemaID != executionSchema+"Report" || p.SchemaVersion != executionVersion || json.Unmarshal(p.Bytes, &report) != nil || !diagnostics.ValidExecution(report) {
		return wire.Response{Err: &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, SafeMessage: "invalid execution report"}}
	}

	// 2. 先持久化用量，即使文件日志关闭或追踪写入失败也保留请求。
	diagnostics.FilterExecution(&report, a.capture())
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
		} else {
			usage.PluginID = caller.PluginID
		}
		if err := a.store.RecordUsage(ctx, usage); err != nil {
			return executionFailure(err)
		}
	}

	// 3. 追踪可用时单独提交详情，重发沿用事件 ID。
	if a.trace != nil {
		if err := a.trace.RecordExecution(ctx, wire.TraceID(ctx), report); err != nil {
			return executionFailure(err)
		}
	}
	return wire.Response{Payload: wire.Payload{Encoding: pb.PayloadEncoding_PAYLOAD_ENCODING_JSON, SchemaID: executionSchema + "Receipt", SchemaVersion: executionVersion, Bytes: []byte("{}")}}
}

// componentParent 核对任意在任已安装组件的活跃 Session，返回 Core 持有的父调用。
func (a *executionRPC) componentParent(ctx context.Context, caller router.Caller, in *wire.Inbound) (*router.Invocation, *pb.ErrorInfo) {
	denied := &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_PERMISSION_DENIED, SafeMessage: "active component session required"}
	if caller.PluginID == "" {
		return nil, denied
	}
	current, ok := a.current(caller.PluginID)
	if !ok || current != caller {
		return nil, denied
	}
	installed, err := a.store.Component.GetInstall(ctx, caller.PluginID)
	if err != nil {
		if errors.Is(err, database.ErrNotFound) {
			return nil, denied
		}
		return nil, executionFailure(err).Err
	}
	if installed.Uninstalled {
		return nil, denied
	}
	// Session 从在途父调用继承 ctx，独立服务调用也由 Broker 附上 Invocation。
	parent, ok := router.ParentInvocation(in)
	if !ok || in.ParentCallID == 0 || wire.TraceID(ctx) == "" {
		return nil, &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, SafeMessage: "active parent invocation required"}
	}
	return parent, nil
}

// executionFailure 报告 ID 冲突；存储故障保留在 Core，避免向组件暴露数据库细节。
func executionFailure(err error) wire.Response {
	if errors.Is(err, state.ErrUsageConflict) || errors.Is(err, tracing.ErrExecutionConflict) {
		return wire.Response{Err: &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_ALREADY_EXISTS, SafeMessage: err.Error()}}
	}
	slog.Error("Core could not record an agent execution", "error", err)
	return wire.Response{Err: &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_INTERNAL, SafeMessage: "could not record agent execution"}}
}

// queryUsage 返回父调用所属用户在该平台实例上的用量。
func (a *executionRPC) queryUsage(ctx context.Context, caller router.Caller, in *wire.Inbound) wire.Response {
	// 1. 授权沿用执行记录；缺少请求者时拒绝，避免空身份匹配到全部用户。
	parent, denied := a.componentParent(ctx, caller, in)
	if denied != nil {
		return wire.Response{Err: denied}
	}
	actor := parent.Event.GetActor()
	p := in.Payload
	var request execution.UsageRequest
	decoder := json.NewDecoder(bytes.NewReader(p.Bytes))
	decoder.DisallowUnknownFields()
	if p.Encoding != pb.PayloadEncoding_PAYLOAD_ENCODING_JSON || p.SchemaID != executionSchema+"UsageRequest" || p.SchemaVersion != executionVersion || !json.Valid(p.Bytes) || decoder.Decode(&request) != nil || request.ToMS <= request.FromMS {
		return wire.Response{Err: &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, SafeMessage: "invalid usage request"}}
	}

	// 2. 身份与上报使用相同的实例和外部用户，缺失时拒绝查询。
	response, err := (&coreusage.Service{Store: a.store}).UserUsage(ctx, actor.GetAdapterInstanceId(), actor.GetExternalUserId(), request)
	if errors.Is(err, coreusage.ErrUserIdentity) {
		return wire.Response{Err: &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, SafeMessage: err.Error()}}
	}
	if err != nil {
		return usageFailure(err)
	}
	raw, err := json.Marshal(response)
	if err != nil {
		return usageFailure(err)
	}
	return wire.Response{Payload: wire.Payload{Encoding: pb.PayloadEncoding_PAYLOAD_ENCODING_JSON, SchemaID: executionSchema + "UsageResponse", SchemaVersion: executionVersion, Bytes: raw}}
}

// usageFailure 在 Core 记录原因，只向组件返回固定说明。
func usageFailure(err error) wire.Response {
	slog.Error("Core could not query agent usage", "error", err)
	return wire.Response{Err: &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_INTERNAL, SafeMessage: "could not query agent usage"}}
}
