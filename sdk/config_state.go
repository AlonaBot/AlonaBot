package sdk

import (
	"context"
	"crypto/sha512"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/AlonaBot/AlonaBot/contracts/configschema"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
	"github.com/AlonaBot/AlonaBot/sdk/config"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
	"github.com/AlonaBot/AlonaBot/sdk/internal/session"
)

// prepareComponentConfig validates plugin or adapter configuration within Core's configuration budget.
func prepareComponentConfig(l session.Launch, boot *pb.Bootstrap, root *Plugin) (registry.PreparedConfig, error) {
	ctx, cancel := context.WithTimeout(l.Runtime.Ctx(), time.Duration(boot.GetPhaseLimits().GetConfigMs())*time.Millisecond)
	defer cancel()
	var loader func(context.Context, json.RawMessage) (json.RawMessage, error)
	if root.onConfigLoad != nil {
		loader = func(ctx context.Context, raw json.RawMessage) (json.RawMessage, error) {
			if !l.Runtime.BeginCallback() {
				return nil, errcode.FailedPrecondition.New("plugin session has stopped")
			}
			defer l.Runtime.EndCallback()
			return callConfigLoad(ctx, root, raw, nil)
		}
	}
	// Development generations read edited configuration again. A normal resume keeps the confirmed values.
	restart := boot.GetDatabaseDescriptor().GetActivationReason() == pb.ActivationReason_ACTIVATION_REASON_RESUME && !strings.HasPrefix(boot.GetGenerationId(), "dev:")
	prepared, err := registry.PrepareConfig(ctx, loader, root.binding.Resources.ConfigSchema, []byte(boot.GetCandidateConfigJson()), restart)
	if err != nil {
		return prepared, err
	}
	if prepared.Schema.HasHot() && root.onConfigChanged == nil {
		return prepared, &validate.Error{Code: pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, Message: "hot config fields require OnConfigChanged"}
	}
	return prepared, nil
}

// configUpdate retains the input fingerprint for idempotent retries after releasing the candidate.
type configUpdate struct {
	baseRevision uint64
	input        [sha512.Size384]byte
	prepared     registry.PreparedConfig
	result       *pb.ConfigUpdateResponse
}

// updateConfig serializes configuration operations and retains the outcome by operation ID within the Session.
func (p *Plugin) updateConfig(ctx context.Context, in *wire.Inbound) wire.Response {
	request := &pb.ConfigUpdateRequest{}
	if err := registry.Decode(in.Payload, request); err != nil {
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
			update.finish("discarded")
		}
	case wire.ServiceConfigStatus:
	}
	return session.ProtoResponse(update.result, nil)
}

// prepareConfigUpdate records a candidate only after preparation succeeds against the current revision.
// Reusing an operation ID requires identical input. The caller holds p.configMu.
func (p *Plugin) prepareConfigUpdate(ctx context.Context, request *pb.ConfigUpdateRequest, update *configUpdate) wire.Response {
	if update != nil {
		if update.baseRevision != request.BaseRevision || request.Revision != request.BaseRevision+1 || update.input != sha512.Sum384([]byte(request.ConfigJson)) {
			return dispatchError(pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, "operation_id has different config input")
		}
		return session.ProtoResponse(update.result, nil)
	}

	// 1. Require a current base revision before preparing a candidate.
	current := p.configState.Load()
	if current.revision != request.BaseRevision || request.Revision != request.BaseRevision+1 {
		return dispatchError(pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, "base revision is not the current config revision")
	}

	// 2. Give the loader the candidate, then compare corrected values with the current values to determine how to apply them.
	schema := p.binding.Resources.ConfigSchema
	var loader func(context.Context, json.RawMessage) (json.RawMessage, error)
	if p.onConfigLoad != nil {
		loader = func(ctx context.Context, raw json.RawMessage) (json.RawMessage, error) {
			return callConfigLoad(ctx, p, raw, current.raw)
		}
	}
	prepared, err := registry.PrepareConfig(ctx, loader, schema, []byte(request.ConfigJson), false)
	if err != nil {
		return dispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, err.Error())
	}
	mode, paths, err := prepared.Schema.Changes(current.raw, prepared.JSON)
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
	p.configUpdates[request.OperationId] = &configUpdate{baseRevision: request.BaseRevision, input: sha512.Sum384([]byte(request.ConfigJson)), prepared: prepared, result: result}
	return session.ProtoResponse(result, nil)
}

// finish keeps the outcome for status and retries. Only prepare needs values and corrections.
func (update *configUpdate) finish(state string) {
	update.result.State = state
	update.result.ConfigJson = ""
	update.result.Corrections = nil
	update.prepared = registry.PreparedConfig{}
}

// applyConfigUpdate applies a prepared candidate with p.configMu held.
// Stale or restart-required candidates fail. A rejected hot update records the failure without replacing the snapshot.
func (p *Plugin) applyConfigUpdate(ctx context.Context, update *configUpdate) wire.Response {
	if update.result.State != "prepared" {
		return session.ProtoResponse(update.result, nil)
	}
	current := p.configState.Load()
	if current.revision != update.baseRevision {
		return dispatchError(pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, "prepared config has a stale base revision")
	}
	if update.result.Mode == string(configschema.ReloadRestart) {
		return dispatchError(pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, "prepared config requires restart")
	}

	if update.result.Mode == string(configschema.ReloadHot) {
		// 1. Build new profile views from the candidate base while readers still use the current snapshot.
		next := &configState{schema: update.prepared.Schema, base: config.Config(update.prepared.Config), raw: update.prepared.JSON, revision: update.result.Revision}
		next, err := next.withOverrides(current.overrides, current.presets)
		if err != nil {
			return dispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, err.Error())
		}

		// 2. Publish the snapshot only after the callback accepts it. Otherwise record the callback error on the operation.
		update.result.State = "applying"
		if err := callConfigChanged(ctx, p, config.Change{PreviousRevision: current.revision, Revision: next.revision,
			Old: current.base, New: next.base, ChangedPaths: slices.Clone(update.result.ChangedPaths)}); err != nil {
			update.result.ErrorMessage = session.ConfigSafeError(err, current.raw, next.raw)
			update.finish("failed")
			return session.ProtoResponse(update.result, nil)
		}
		p.configState.Store(next)
	}

	update.finish("applied")
	return session.ProtoResponse(update.result, nil)
}

// callConfigLoad invokes the load callback, logs its failure and converts a panic to an error.
// The SDK runs it on a separate goroutine, where an unrecovered panic would end the process.
func callConfigLoad(ctx context.Context, p *Plugin, raw, previous json.RawMessage) (loaded json.RawMessage, err error) {
	ctx, leave := session.EnterComponentLog(ctx)
	defer leave()
	defer func() {
		if value := recover(); value != nil {
			err = fmt.Errorf("OnConfigLoad panicked: %v", value)
			session.LogPanic(ctx, "OnConfigLoad", session.ConfigSafeError(err, raw, previous))
		}
	}()
	loaded, err = p.onConfigLoad(ctx, slices.Clone(raw))
	if err != nil {
		registry.Logger(ctx).Error("OnConfigLoad rejected the configuration", "err", session.ConfigSafeError(err, raw, previous))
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

// setConfig publishes the base configuration at the given revision, dropping earlier
// config operations and all profile overrides.
func (p *Plugin) setConfig(prepared registry.PreparedConfig, revision uint64) {
	p.configUpdates = nil
	p.configState.Store(&configState{schema: prepared.Schema, base: config.Config(prepared.Config), raw: prepared.JSON, revision: revision,
		values: map[string]config.Config{}, overrides: map[string]map[string]json.RawMessage{}})
}

// configSchemaHash omits the implicit empty schema from REGISTER.
func (p *Plugin) configSchemaHash() []byte {
	if len(p.binding.Resources.ConfigSchema) == 0 {
		return nil
	}
	return p.configState.Load().schema.Hash()
}

// configState keeps the base and all profile views at the same revision.
type configState struct {
	schema    *configschema.Schema
	base      config.Config
	raw       []byte
	revision  uint64
	values    map[string]config.Config
	overrides map[string]map[string]json.RawMessage
	presets   *pb.ConfigPresets
}

// setProfileOverrides validates and publishes the complete override snapshot.
func (p *Plugin) setProfileOverrides(ctx context.Context, raw string, presets *pb.ConfigPresets) error {
	// 1. Decode the complete replacement before locking the current snapshot.
	var overrides map[string]map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &overrides); err != nil {
		return fmt.Errorf("decode profile overrides: %w", err)
	}
	if overrides == nil {
		return fmt.Errorf("profile overrides must be a JSON object")
	}

	// 2. Publish only after every profile validates against the same base.
	p.configMu.Lock()
	defer p.configMu.Unlock()
	current := p.configState.Load()
	views, err := current.withOverrides(overrides, presets)
	if err != nil {
		return err
	}
	p.configState.Store(views)
	for _, fields := range overrides {
		for path, value := range fields {
			registry.WarnLegacyChatOptions(ctx, current.schema, path, value)
		}
	}
	return nil
}

// withOverrides keeps the public profile map and builds each shared preset once.
func (current *configState) withOverrides(overrides map[string]map[string]json.RawMessage, presets *pb.ConfigPresets) (*configState, error) {
	// 1. Older Core versions supply only profile IDs. New versions also send unbound presets.
	fieldsByID := make(map[string]map[string]json.RawMessage)
	if raw := presets.GetUnboundOverridesJson(); raw != "" {
		if err := json.Unmarshal([]byte(raw), &fieldsByID); err != nil {
			return nil, fmt.Errorf("decode unbound overrides: %w", err)
		}
		if fieldsByID == nil {
			return nil, fmt.Errorf("unbound overrides must be a JSON object")
		}
	}
	for id, fields := range overrides {
		if id == "" || (id == "default" && presets == nil) {
			return nil, fmt.Errorf("profile %q cannot have overrides", id)
		}
		if presets != nil {
			presetID := presets.Bindings[id]
			if presetID == "" {
				return nil, fmt.Errorf("missing preset binding for profile %q", id)
			}
			id = presetID
		}
		fieldsByID[id] = fields
	}

	// 2. Rebuild views against the same base before publishing the snapshot.
	views := &configState{schema: current.schema, base: current.base, raw: current.raw, revision: current.revision, overrides: overrides, presets: presets, values: make(map[string]config.Config, len(fieldsByID))}
	for id, fields := range fieldsByID {
		if fields == nil {
			return nil, fmt.Errorf("preset %q overrides must be a JSON object", id)
		}
		values, err := current.base.WithOverrides(fields)
		if err != nil {
			return nil, fmt.Errorf("preset %q: %w", id, err)
		}
		views.values[id] = values
	}
	return views, nil
}

// presetFor resolves the component's own binding from the same snapshot as its values.
func (current *configState) presetFor(profileID string) string {
	if current.presets == nil {
		return profileID
	}
	if profileID == "" {
		profileID = "default"
	}
	return current.presets.Bindings[profileID]
}

// changeProfileOverrides replaces the profile views with the override snapshot from Core.
func (p *Plugin) changeProfileOverrides(ctx context.Context, in *wire.Inbound) wire.Response {
	request := &pb.ProfileSetOverridesRequest{}
	if err := registry.Decode(in.Payload, request); err != nil {
		return dispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, err.Error())
	}
	if err := p.setProfileOverrides(ctx, request.GetProfileOverridesJson(), request.GetConfigPresets()); err != nil {
		return dispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, err.Error())
	}
	return session.ProtoResponse(&pb.ProfileSetOverridesResponse{}, nil)
}

// profileContextKey attaches the invocation's frozen profile, config preset, and snapshot to context.Context.
type profileContextKey struct{}

type profileContextValue struct {
	plugin    *Plugin
	profileID string
	presetID  string
	config    config.Config
}

// freezeProfile captures the selected profile and config preset snapshot for this invocation.
func (c *invocation) freezeProfile(invocation *pb.InvocationContext) {
	c.profileID = invocation.GetProfileId()
	views := c.plugin.configState.Load()
	c.presetID = views.presetFor(c.profileID)
	c.config = views.base
	if values, ok := views.values[c.presetID]; ok {
		c.config = values
	}
	if c.ctx != nil {
		c.ctx = context.WithValue(c.ctx, profileContextKey{}, profileContextValue{
			plugin:    c.plugin,
			profileID: c.profileID,
			presetID:  c.presetID,
			config:    c.config,
		})
	}
}

// configForTarget resolves a read-only configuration view for 0 arguments, nil, a preset ID string, or a context.Context.
func (p *Plugin) configForTarget(target ...any) config.Config {
	current := p.configState.Load()
	if current == nil {
		panic("config is not prepared")
	}
	if len(target) == 0 {
		return current.base
	}
	if len(target) > 1 {
		panic("Config accepts at most one target (context.Context, string, or nil)")
	}
	switch v := target[0].(type) {
	case nil:
		return current.base
	case string:
		if v == "" || v == "default" {
			return current.base
		}
		if view, ok := current.values[v]; ok {
			return view
		}
		return current.base
	case context.Context:
		if v == nil {
			return current.base
		}
		if bound, ok := v.Value(profileContextKey{}).(profileContextValue); ok {
			if bound.plugin == p {
				return bound.config
			}
			if view, exists := current.values[current.presetFor(bound.profileID)]; exists {
				return view
			}
		}
		return current.base
	default:
		panic(fmt.Sprintf("Config target must be context.Context, string, or nil; got %T", target[0]))
	}
}

// configSnapshots publishes the plugin configuration and its profile views together.
type configSnapshots struct{ atomic.Pointer[configState] }

// Overrides reads the current immutable profile map for the component runtime.
func (s *configSnapshots) Overrides() map[string]map[string]json.RawMessage {
	if views := s.Load(); views != nil {
		return views.overrides
	}
	return nil
}
