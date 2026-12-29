// Package edit 提供配置文件的覆盖写入和发布。
package edit

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/AlonaBot/AlonaBot/contracts/configschema"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/config"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
	"github.com/AlonaBot/AlonaBot/internal/core/profile"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
	"github.com/AlonaBot/AlonaBot/internal/core/tool"
)

// Profiles 在现有目录锁与实例锁内建立管理快照；插件写入还持有相应包锁。
func (s *Editor) Profiles(ctx context.Context, lockedID string) (*profile.Service, error) {
	return profile.New(ctx, profile.Options{Store: s.Store, Settings: s.Settings, Schema: func(ctx context.Context, id string) (*configschema.Schema, error) {
		if id != lockedID {
			unlock := s.Locks.Lock(id)
			defer unlock()
		}
		return s.ProfileSchema(ctx, id)
	}})
}

// ScopedProfiles 只使用调用方已在组件锁内读取的声明，避免插件请求再次等待组件锁。
func (s *Editor) ScopedProfiles(ctx context.Context, lockedID string, schema *configschema.Schema) (*profile.Service, error) {
	return profile.NewScoped(ctx, s.Store, s.Settings, lockedID, schema)
}

// ProfileSchema 读取允许 Profile 覆盖的 Active Schema；代码配置与无声明时返回 nil。
func (s *Editor) ProfileSchema(ctx context.Context, id string) (*configschema.Schema, error) {
	if s.Projection.CodeConfig(id) != nil {
		return nil, nil
	}
	return profile.ReadActiveSchema(ctx, s.Store.Component, id, func(ctx context.Context, id, _ string) (*configschema.Schema, error) {
		raw, err := s.Config.Schema(ctx, id)
		if err != nil || len(raw) == 0 {
			return nil, err
		}
		schema, _ := configschema.Parse(raw) // configResources 已校验声明。
		return schema, nil
	})
}

// ProfileSummary 按 ID 查询配置文件及其当前会话数；指定 pluginID 时附带该组件绑定的配置方案 ID。
func ProfileSummary(ctx context.Context, profiles *profile.Service, selectedID, pluginID string) (*pb.ProfileSummary, error) {
	all, err := profiles.ListWithSessions(ctx)
	if err != nil {
		return nil, err
	}
	return profileSummary(all, profiles, selectedID, pluginID)
}

// profileSummary 从同一份会话统计中提取当前配置文件及组件方案。
func profileSummary(all []profile.Summary, profiles *profile.Service, selectedID, pluginID string) (*pb.ProfileSummary, error) {
	for _, p := range all {
		if p.ID == selectedID {
			summary := &pb.ProfileSummary{Id: p.ID, Name: p.Name, Sessions: uint64(p.Sessions)}
			if pluginID != "" {
				summary.PresetId = profiles.PluginPresetID(p.ID, pluginID)
			}
			return summary, nil
		}
	}
	return nil, &validate.Error{Code: pb.ErrorCode_ERROR_CODE_NOT_FOUND, Message: "profile not found: " + selectedID}
}

// SetServiceProfileField 保存当前配置文件的字段。默认方案写入 Pending，在父调用结束后重载。
// partialErr 保留提交后的错误，err 表示无法构造成功响应。
func (s *Editor) SetServiceProfileField(ctx context.Context, profiles *profile.Service, pluginID string, schema *configschema.Schema, selectedID string, parent *router.Invocation, request *pb.ProfileSetRequest) (result *pb.ProfileSetResponse, partialErr, err error) {
	// 1. 验证配置文件字段和值，移除覆盖时允许 JSON null。
	if schema == nil || !slices.Contains(schema.ProfilePaths(), request.Path) {
		return nil, nil, problem.Invalid("profile validation failed at " + request.Path + ": field is not marked for profiles")
	}
	value := json.RawMessage(request.ValueJson)
	remove := bytes.Equal(bytes.TrimSpace(value), []byte("null"))
	if !remove {
		if err := schema.ValidateProfileValue(request.Path, value); err != nil {
			return nil, nil, err
		}
	}
	all, err := profiles.ListWithSessions(ctx)
	if err != nil {
		return nil, nil, err
	}
	current, err := profileSummary(all, profiles, selectedID, pluginID)
	if err != nil {
		return nil, nil, err
	}

	// 2. 确定目标组件当前绑定的配置方案：使用默认方案时写入 Pending 并重载，使用命名方案时直接更新该共享方案。
	presetID := current.PresetId
	reloading := presetID == ""
	var presetName string
	var affectedProfileIDs []string
	var affectedSessions uint64
	for _, item := range all {
		if profiles.PluginPresetID(item.ID, pluginID) == presetID {
			affectedProfileIDs = append(affectedProfileIDs, item.ID)
			affectedSessions += uint64(item.Sessions)
		}
	}
	if reloading {
		if err := s.Config.ReconcileBeforeWrite(ctx, pluginID); err != nil {
			return nil, nil, err
		}
		configurations := s.Config.Configurations()
		if _, found, err := configurations.Pending(ctx, pluginID); err != nil {
			return nil, nil, err
		} else if found {
			return nil, nil, problem.Precondition("plugin already has pending config")
		}
		active, err := s.Store.Component.Active(ctx, pluginID)
		if err != nil {
			return nil, nil, err
		}
		if active == "" {
			return nil, nil, problem.Precondition("plugin has no active generation")
		}
		raw, err := s.Store.Component.EffectiveGenerationConfig(ctx, active)
		if err != nil {
			return nil, nil, err
		}
		var changed []byte
		if remove {
			var patch any = json.RawMessage("null")
			parts := strings.Split(request.Path, ".")
			for i := len(parts) - 1; i >= 0; i-- {
				patch = map[string]any{parts[i]: patch}
			}
			encoded, err := json.Marshal(patch)
			if err != nil {
				return nil, nil, err
			}
			changed, err = config.MergePatch([]byte(raw), encoded)
			if err != nil {
				return nil, nil, err
			}
		} else {
			changed, err = schema.ApplyProfile(json.RawMessage(raw), map[string]json.RawMessage{request.Path: value})
			if err != nil {
				return nil, nil, err
			}
		}
		if _, err := configurations.Replace(ctx, pluginID, active, changed); err != nil {
			return nil, nil, err
		}
		parent.AfterFinished(func() {
			startProfileReload(ctx, pluginID, func(ctx context.Context) error {
				return s.Config.Reload(ctx, pluginID, false)
			})
		})
	} else {
		preset, err := profiles.PresetByID(pluginID, presetID)
		if err != nil {
			return nil, nil, err
		}
		presetName = preset.Name
		partialErr = s.ChangeProfileOverrides(ctx, profiles, pluginID, func() error {
			return profiles.UpdatePreset(ctx, pluginID, presetID, profile.PresetPatch{Overrides: map[string]json.RawMessage{request.Path: value}})
		})
		var committed *profile.CommittedError
		if partialErr != nil && !errors.As(partialErr, &committed) {
			return nil, nil, partialErr
		}
	}
	return &pb.ProfileSetResponse{
		Profile:            current,
		Reloading:          reloading,
		PresetId:           presetID,
		PresetName:         presetName,
		AffectedProfileIds: affectedProfileIDs,
		AffectedSessions:   affectedSessions,
	}, partialErr, nil
}

// ReplaceServiceProfileField 替换配置文件、Pending 与基础配置中的匹配值。
// 部分引用已更新时通过 partialErr 返回发布错误，err 表示无法构造成功响应。
func (s *Editor) ReplaceServiceProfileField(ctx context.Context, profiles *profile.Service, pluginID string, schema *configschema.Schema, request *pb.ProfileReplaceFieldRequest) (result *pb.ProfileReplaceFieldResponse, partialErr, err error) {
	// 1. 校验可替换字段、secret 限制和旧值、新值。
	if schema == nil || !slices.Contains(schema.ProfilePaths(), request.Path) {
		return nil, nil, problem.Invalid("profile validation failed at " + request.Path + ": field is not marked for profiles")
	}
	for _, secretPath := range schema.SecretPaths() {
		if strings.Join(secretPath, ".") == request.Path {
			return nil, nil, problem.Invalid("profile validation failed at " + request.Path + ": secret field cannot be replaced")
		}
	}
	oldRaw := json.RawMessage(strings.TrimSpace(request.OldValueJson))
	if len(oldRaw) == 0 || !json.Valid(oldRaw) {
		return nil, nil, problem.Invalid("old_value_json must be valid JSON")
	}
	newRaw := json.RawMessage(strings.TrimSpace(request.NewValueJson))
	remove := len(newRaw) == 0 || bytes.Equal(newRaw, []byte("null"))
	if !remove {
		if err := schema.ValidateProfileValue(request.Path, newRaw); err != nil {
			return nil, nil, err
		}
	}

	if err := s.Config.ReconcileBeforeWrite(ctx, pluginID); err != nil {
		return nil, nil, err
	}

	// 2. 读取同一凭证持有的发布草稿，并收集返回结果所需的配置文件摘要。
	var previous *state.RewriteFieldResult
	if value, ok := s.profileReplacements.Load(pluginID); ok {
		replacement := value.(*profileReplacement)
		if replacement.grant != request.AdminGrant {
			return nil, nil, problem.Precondition("plugin management is in progress: " + pluginID)
		}
		snapshot := replacement.rewritten
		pending, err := s.profileReplacementDraft(ctx, pluginID, replacement)
		if err != nil {
			return nil, nil, err
		}
		snapshot.Pending = pending
		previous = &snapshot
	}
	all, err := profiles.ListWithSessions(ctx)
	if err != nil {
		return nil, nil, err
	}
	byID := make(map[string]profile.Summary, len(all))
	for _, item := range all {
		byID[item.ID] = item
	}

	// 3. 原子改写引用，再发布已更新的覆盖和基础配置。
	rewritten, err := s.Store.RewriteProfileFieldReferences(ctx, pluginID, request.Path, oldRaw, newRaw, previous, profile.OverrideValidator(pluginID, schema))
	if err != nil {
		return nil, nil, err
	}
	result = &pb.ProfileReplaceFieldResponse{
		UpdatedPending: rewritten.UpdatedPending,
	}
	seenProfiles := make(map[string]bool)
	for _, presetID := range rewritten.UpdatedPresetIDs {
		for _, id := range profiles.PresetProfileIDs(pluginID, presetID) {
			if seenProfiles[id] {
				continue
			}
			seenProfiles[id] = true
			item := byID[id]
			result.UpdatedProfiles = append(result.UpdatedProfiles, &pb.ProfileSummary{Id: id, Name: item.Name, Sessions: uint64(item.Sessions), PresetId: presetID})
		}
	}

	if len(rewritten.UpdatedPresetIDs) > 0 {
		partialErr = s.notifyProfileOverrides(ctx, pluginID)
	}
	if rewritten.UpdatedBase || previous != nil {
		applied, err := s.publishRewrittenBase(ctx, pluginID, request.AdminGrant, rewritten)
		if err != nil && len(rewritten.UpdatedPresetIDs) == 0 && !rewritten.UpdatedPending {
			return nil, nil, err
		}
		result.UpdatedBase = applied && rewritten.UpdatedBase
		partialErr = errors.Join(partialErr, err)
	}
	return result, partialErr, nil
}

// PatchProfilePlugin 管理页与命令共用配置文件开关，只在提交后取消对应 Agent 任务。
func (s *Editor) PatchProfilePlugin(ctx context.Context, profiles *profile.Service, profileID, pluginID string, patch profile.PluginPatch) error {
	change := func() error {
		err := profiles.PatchPlugin(ctx, profileID, pluginID, patch)
		var committed *profile.CommittedError
		if err != nil && !errors.As(err, &committed) {
			return err
		}
		if patch.Enabled != nil && !*patch.Enabled && profiles.IsAgent(pluginID) && s.CancelAgentProfile != nil {
			s.CancelAgentProfile(pluginID, profileID)
		}
		// 单独切换开关只刷新命令，覆盖变更由 changeProfileOverrides 统一发布。
		if patch.PresetID == nil && len(patch.Overrides) == 0 && s.Router != nil {
			s.Router.CommandsChanged()
		}
		return err
	}
	if patch.PresetID == nil && len(patch.Overrides) == 0 {
		return change()
	}
	return s.ChangeProfileOverrides(ctx, profiles, pluginID, change)
}

// ChangeProfileOverrides 在写入提交后刷新命令与在线覆盖，并汇总提交后发生的错误。
func (s *Editor) ChangeProfileOverrides(ctx context.Context, profiles *profile.Service, pluginID string, change func() error) error {
	// 1. 复制和删除配置文件时比较各插件的方案绑定，单插件编辑直接通知目标。
	ids := []string{pluginID}
	before := make(map[string]map[string]string)
	if pluginID == "" {
		plugins, err := profiles.Plugins(profile.Default)
		if err != nil {
			return err
		}
		ids = nil
		for _, plugin := range plugins {
			ids = append(ids, plugin.PluginID)
			before[plugin.PluginID] = profiles.PresetBindings(plugin.PluginID)
		}
	}

	// 2. 写入失败直接返回，已提交的写入继续发布在线状态。
	changeErr := change()
	var committed *profile.CommittedError
	if changeErr != nil && !errors.As(changeErr, &committed) {
		return changeErr
	}
	if s.Router != nil {
		s.Router.CommandsChanged()
	}

	// 3. 刷新失败时跳过旧快照比较，在线通知会重新读取已提交的覆盖。
	var failures []error
	for _, id := range ids {
		if changeErr != nil || pluginID != "" || !maps.Equal(before[id], profiles.PresetBindings(id)) {
			failures = append(failures, s.notifyProfileOverrides(ctx, id))
		}
	}
	if err := errors.Join(failures...); err != nil {
		return &profile.CommittedError{Err: errors.Join(changeErr, err)}
	}
	return changeErr
}

// notifyProfileOverrides 在提交后脱离请求取消，保留响应关联，交付仍随运行队列停止。
func (s *Editor) notifyProfileOverrides(ctx context.Context, pluginID string) error {
	if err := s.Notifications.NotifyProfileOverrides(context.WithoutCancel(ctx), pluginID); err != nil {
		return fmt.Errorf("notify profile overrides for %s: %w", pluginID, err)
	}
	return nil
}

// DefaultProfileTools 将全局覆盖投影为配置文件的工具与操作身份。
func (s *Editor) DefaultProfileTools(ctx context.Context) (profile.ToolPolicies, error) {
	// 1. 读取全局策略及同名条目的当前目录身份。
	entries, err := s.Tools.Policies(ctx)
	if err != nil {
		return profile.ToolPolicies{}, err
	}

	// 2. 同名工具与操作共用覆盖；声明缺失时按名字语法选择展示身份。
	items := []profile.ToolPolicy{}
	for _, entry := range entries {
		if entry.Override == pb.ToolPolicy_TOOL_POLICY_UNSPECIFIED {
			continue
		}

		policy := tool.PolicyName(entry.Override)
		isTool := slices.Contains(entry.Identities, tool.ToolIdentity)
		operation := slices.Contains(entry.Identities, tool.OperationIdentity)
		if len(entry.Identities) == 0 {
			isTool = validate.IsServiceName(entry.Service)
			operation = !isTool
		}
		if operation {
			items = append(items, profile.ToolPolicy{Operation: &profile.Operation{PluginID: entry.PluginID, Name: entry.Service}, Policy: policy})
		}
		if isTool {
			items = append(items, profile.ToolPolicy{Tool: entry.PluginID + "/" + entry.Service, Policy: policy})
		}
	}

	return profile.ToolPolicies{Items: items}, nil
}
