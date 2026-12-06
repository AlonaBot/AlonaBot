package sdk

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/AlonaBot/AlonaBot/contracts/configschema"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"github.com/AlonaBot/AlonaBot/sdk/config"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
)

// prepareComponentConfig 让插件与 Adapter 共用配置阶段的回调、校正和恢复约束。
func prepareComponentConfig(l launch, boot *pb.Bootstrap, root *Plugin) (config.Prepared, error) {
	ctx, cancel := context.WithTimeout(l.runtime.ctx, time.Duration(boot.GetPhaseLimits().GetConfigMs())*time.Millisecond)
	defer cancel()
	var loader config.Loader
	if root.onConfigLoad != nil {
		loader = func(ctx context.Context, raw json.RawMessage) (json.RawMessage, error) {
			if !l.runtime.beginCallback() {
				return nil, errcode.FailedPrecondition.New("plugin session has stopped")
			}
			defer l.runtime.callbacks.Done()
			loaded, err := root.onConfigLoad(ctx, raw)
			if err != nil {
				componentLogger(ctx).ErrorContext(ctx, fmt.Sprintf("OnConfigLoad rejected the configuration: %v", err), "err", err)
			}
			return loaded, err
		}
	}
	// 开发代次重新读取编辑文件；普通恢复须保持已确认配置。
	restart := boot.GetDatabaseDescriptor().GetActivationReason() == pb.ActivationReason_ACTIVATION_REASON_RESUME && !strings.HasPrefix(boot.GetGenerationId(), "dev:")
	prepared, err := config.Prepare(ctx, loader, root.binding.Resources.ConfigSchema, []byte(boot.GetCandidateConfigJson()), restart)
	if err != nil {
		return prepared, err
	}
	declaration, _ := configschema.Parse(root.binding.Resources.ConfigSchema)
	if declaration != nil && declaration.HasHot() && root.onConfigChanged == nil {
		return prepared, &validate.Error{Code: pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, Message: "hot config fields require OnConfigChanged"}
	}
	return prepared, nil
}

// configUpdate 保留操作的原始输入、候选值和最新响应，由 Plugin.configMu 保护。
type configUpdate struct {
	request  *pb.ConfigUpdateRequest
	prepared config.Prepared
	result   *pb.ConfigUpdateResponse
}

// updateConfig 串行执行 Session 内的配置准备、应用、丢弃与查询，同一操作 ID 保留处理结果。
func (p *Plugin) updateConfig(ctx context.Context, in *wire.Inbound) wire.Response {
	request := &pb.ConfigUpdateRequest{}
	if err := decodeInvocation(in.Payload, request); err != nil {
		return dispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, err.Error())
	}
	if request.OperationId == "" {
		return dispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "operation_id is required")
	}

	p.configMu.Lock()
	defer p.configMu.Unlock()
	if p.configUpdates == nil {
		p.configUpdates = map[string]*configUpdate{}
	}
	update := p.configUpdates[request.OperationId]
	if in.Target == wire.ServiceConfigPrepare {
		return p.prepareConfigUpdate(ctx, request, update)
	}
	if update == nil {
		return dispatchError(pb.ErrorCode_ERROR_CODE_NOT_FOUND, "config operation is not known by this session")
	}

	switch in.Target {
	case wire.ServiceConfigApply:
		return p.applyConfigUpdate(ctx, update)
	case wire.ServiceConfigDiscard:
		if update.result.State == "prepared" {
			update.result.State = "discarded"
			update.prepared = config.Prepared{}
		}
	case wire.ServiceConfigStatus:
	}
	return adapterResponse(update.result, nil)
}

// prepareConfigUpdate 依据当前修订准备配置候选；只在准备成功后写入 p.configUpdates。
// 已存在的 OperationId 仅在输入一致时复用结果。调用方须持有 p.configMu。
func (p *Plugin) prepareConfigUpdate(ctx context.Context, request *pb.ConfigUpdateRequest, update *configUpdate) wire.Response {
	if update != nil {
		if update.request.BaseRevision != request.BaseRevision || update.request.Revision != request.Revision || update.request.ConfigJson != request.ConfigJson {
			return dispatchError(pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, "operation_id has different config input")
		}
		return adapterResponse(update.result, nil)
	}

	// 1. 校验准备操作的基准修订，禁止从旧配置建立候选。
	current := p.configState.Load()
	if current.revision != request.BaseRevision || request.Revision != request.BaseRevision+1 {
		return dispatchError(pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, "base revision is not the current config revision")
	}

	// 2. 交付加载回调并校正候选，按新旧配置决定应用方式。
	schema := p.binding.Resources.ConfigSchema
	if len(schema) == 0 {
		schema = []byte("{}")
	}
	var loader config.Loader
	if p.onConfigLoad != nil {
		loader = func(ctx context.Context, raw json.RawMessage) (json.RawMessage, error) {
			value, err := p.onConfigLoad(ctx, raw)
			if err != nil {
				componentLogger(ctx).ErrorContext(ctx, fmt.Sprintf("OnConfigLoad rejected the configuration: %v", err), "err", err)
			}
			return value, err
		}
	}
	prepared, err := config.Prepare(ctx, loader, schema, []byte(request.ConfigJson), false)
	if err != nil {
		return dispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, err.Error())
	}
	declaration, _ := configschema.Parse(schema)
	mode, paths, err := declaration.Changes(current.raw, prepared.JSON)
	if err != nil {
		return dispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, err.Error())
	}

	// 3. 记下候选和校正回执，供后续应用、丢弃或查询复用。
	result := &pb.ConfigUpdateResponse{State: "prepared", Mode: string(mode), ConfigJson: string(prepared.JSON), ChangedPaths: paths, Revision: request.Revision}
	if mode == configschema.ReloadNone {
		result.Revision = current.revision
	}
	for _, c := range prepared.Corrections {
		result.Corrections = append(result.Corrections, &pb.ConfigCorrection{Path: c.Path, Reason: string(c.Reason), OriginalJson: string(c.Old)})
	}
	p.configUpdates[request.OperationId] = &configUpdate{request: request, prepared: prepared, result: result}
	return adapterResponse(result, nil)
}

// applyConfigUpdate 在 p.configMu 保护下应用预备候选，拒绝旧修订和要求重启的候选。
// 热更新失败时记录失败原因并保留原配置快照，已完成的操作返回原结果。
func (p *Plugin) applyConfigUpdate(ctx context.Context, update *configUpdate) wire.Response {
	if update.result.State != "prepared" {
		return adapterResponse(update.result, nil)
	}
	current := p.configState.Load()
	if current.revision != update.request.BaseRevision {
		return dispatchError(pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, "prepared config has a stale base revision")
	}
	if update.result.Mode == string(configschema.ReloadRestart) {
		return dispatchError(pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, "prepared config requires restart")
	}

	if update.result.Mode == string(configschema.ReloadHot) {
		// 1. 基于新基础配置重建现有 Profile 视图，此时仍保留旧快照。
		next := &configSnapshot{base: update.prepared.Values, raw: update.prepared.JSON, revision: update.result.Revision}
		next, err := next.withOverrides(current.overrides)
		if err != nil {
			return dispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, err.Error())
		}

		// 2. 回调成功才发布候选，失败时只更新本次操作的状态与错误。
		update.result.State = "applying"
		if err := callConfigChanged(ctx, p, config.Change{PreviousRevision: current.revision, Revision: next.revision,
			Old: current.base, New: next.base, ChangedPaths: slices.Clone(update.result.ChangedPaths)}); err != nil {
			update.result.State, update.result.ErrorMessage = "failed", err.Error()
			return adapterResponse(update.result, nil)
		}
		p.configState.Store(next)
	}

	update.result.State = "applied"
	return adapterResponse(update.result, nil)
}

// callConfigChanged 调用热更新回调，将回调 panic 转为错误交给配置操作记录。
func callConfigChanged(ctx context.Context, p *Plugin, change config.Change) (err error) {
	defer func() {
		if value := recover(); value != nil {
			err = fmt.Errorf("OnConfigChanged panicked: %v", value)
		}
	}()
	return p.onConfigChanged(ctx, change)
}
