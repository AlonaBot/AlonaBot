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

type configUpdate struct {
	request  *pb.ConfigUpdateRequest
	prepared config.Prepared
	result   *pb.ConfigUpdateResponse
}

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
		if update != nil {
			if update.request.BaseRevision != request.BaseRevision || update.request.Revision != request.Revision || update.request.ConfigJson != request.ConfigJson {
				return dispatchError(pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, "operation_id has different config input")
			}
			return adapterResponse(update.result, nil)
		}
		current := p.configState.Load()
		if current.revision != request.BaseRevision || request.Revision != request.BaseRevision+1 {
			return dispatchError(pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, "base revision is not the current config revision")
		}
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
		result := &pb.ConfigUpdateResponse{State: "prepared", Mode: string(mode), ConfigJson: string(prepared.JSON), ChangedPaths: paths, Revision: request.Revision}
		if mode == configschema.ReloadNone {
			result.Revision = current.revision
		}
		for _, c := range prepared.Corrections {
			result.Corrections = append(result.Corrections, &pb.ConfigCorrection{Path: c.Path, Reason: string(c.Reason), OriginalJson: string(c.Old)})
		}
		update = &configUpdate{request: request, prepared: prepared, result: result}
		p.configUpdates[request.OperationId] = update
		return adapterResponse(result, nil)
	}
	if update == nil {
		return dispatchError(pb.ErrorCode_ERROR_CODE_NOT_FOUND, "config operation is not known by this session")
	}
	switch in.Target {
	case wire.ServiceConfigApply:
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
			next := &configSnapshot{base: update.prepared.Values, raw: update.prepared.JSON, revision: update.result.Revision}
			next, err := next.withOverrides(current.overrides)
			if err != nil {
				return dispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, err.Error())
			}
			update.result.State = "applying"
			if err := callConfigChanged(ctx, p, config.Change{PreviousRevision: current.revision, Revision: next.revision,
				Old: current.base, New: next.base, ChangedPaths: slices.Clone(update.result.ChangedPaths)}); err != nil {
				update.result.State, update.result.ErrorMessage = "failed", err.Error()
				return adapterResponse(update.result, nil)
			}
			p.configState.Store(next)
		}
		update.result.State = "applied"
	case wire.ServiceConfigDiscard:
		if update.result.State == "prepared" {
			update.result.State = "discarded"
			update.prepared = config.Prepared{}
		}
	case wire.ServiceConfigStatus:
	}
	return adapterResponse(update.result, nil)
}

func callConfigChanged(ctx context.Context, p *Plugin, change config.Change) (err error) {
	defer func() {
		if value := recover(); value != nil {
			err = fmt.Errorf("OnConfigChanged panicked: %v", value)
		}
	}()
	return p.onConfigChanged(ctx, change)
}
