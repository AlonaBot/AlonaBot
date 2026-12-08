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

// prepareComponentConfig validates plugin or adapter configuration within Core's configuration budget.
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
			return callConfigLoad(ctx, root, raw)
		}
	}
	// Development generations read edited configuration again. A normal resume keeps the confirmed values.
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

// configUpdate holds the original request, candidate and latest response under Plugin.configMu.
type configUpdate struct {
	request  *pb.ConfigUpdateRequest
	prepared config.Prepared
	result   *pb.ConfigUpdateResponse
}

// updateConfig serializes configuration operations and retains the outcome by operation ID within the Session.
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

// prepareConfigUpdate records a candidate only after preparation succeeds against the current revision.
// Reusing an operation ID requires identical input. The caller holds p.configMu.
func (p *Plugin) prepareConfigUpdate(ctx context.Context, request *pb.ConfigUpdateRequest, update *configUpdate) wire.Response {
	if update != nil {
		if update.request.BaseRevision != request.BaseRevision || update.request.Revision != request.Revision || update.request.ConfigJson != request.ConfigJson {
			return dispatchError(pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, "operation_id has different config input")
		}
		return adapterResponse(update.result, nil)
	}

	// 1. Require a current base revision before preparing a candidate.
	current := p.configState.Load()
	if current.revision != request.BaseRevision || request.Revision != request.BaseRevision+1 {
		return dispatchError(pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, "base revision is not the current config revision")
	}

	// 2. Give the loader the candidate, then compare corrected values with the current values to determine how to apply them.
	schema := p.binding.Resources.ConfigSchema
	if len(schema) == 0 {
		schema = []byte("{}")
	}
	var loader config.Loader
	if p.onConfigLoad != nil {
		loader = func(ctx context.Context, raw json.RawMessage) (json.RawMessage, error) {
			return callConfigLoad(ctx, p, raw)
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

	// 3. Retain the candidate and corrections for apply, discard and status requests.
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

// applyConfigUpdate applies a prepared candidate with p.configMu held.
// Stale or restart-required candidates fail. A rejected hot update records the failure without replacing the snapshot.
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
		// 1. Build new profile views from the candidate base while readers still use the current snapshot.
		next := &configSnapshot{base: update.prepared.Values, raw: update.prepared.JSON, revision: update.result.Revision}
		next, err := next.withOverrides(current.overrides)
		if err != nil {
			return dispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, err.Error())
		}

		// 2. Publish the snapshot only after the callback accepts it. Otherwise record the callback error on the operation.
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

// callConfigLoad invokes the load callback, logs its failure and converts a panic to an error.
// config.Prepare runs it on a separate goroutine, where an unrecovered panic would end the process.
func callConfigLoad(ctx context.Context, p *Plugin, raw json.RawMessage) (loaded json.RawMessage, err error) {
	defer enterComponentLog(ctx)()
	defer func() {
		if value := recover(); value != nil {
			logPanic(ctx, "OnConfigLoad", value)
			err = fmt.Errorf("OnConfigLoad panicked: %v", value)
		}
	}()
	loaded, err = p.onConfigLoad(ctx, raw)
	if err != nil {
		contextLogger(ctx).Error(fmt.Sprintf("OnConfigLoad rejected the configuration: %v", err), "err", err)
	}
	return loaded, err
}

// callConfigChanged invokes the hot-update callback and converts a panic to an operation error.
func callConfigChanged(ctx context.Context, p *Plugin, change config.Change) (err error) {
	defer func() {
		if value := recover(); value != nil {
			err = fmt.Errorf("OnConfigChanged panicked: %v", value)
		}
	}()
	return p.onConfigChanged(ctx, change)
}
