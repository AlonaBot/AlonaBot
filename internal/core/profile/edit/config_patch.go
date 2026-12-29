package edit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/AlonaBot/AlonaBot/contracts/configschema"
	"github.com/AlonaBot/AlonaBot/internal/core/config"
	"github.com/AlonaBot/AlonaBot/internal/core/config/apply"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
	"github.com/AlonaBot/AlonaBot/internal/core/profile"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
)

// PatchOwnConfig 按目标配置方案应用插件自身的配置补丁。
// presetID 为空或 "default" 时直接修改默认配置；为其他配置方案 ID 时按 Schema 自动分流：
// 标有 profile 的非密钥字段写入该配置方案覆盖并即时推送，其余全局字段路由到默认配置。
func (s *Editor) PatchOwnConfig(
	ctx context.Context,
	catalogLock, instanceLock *sync.Mutex,
	caller router.Caller,
	baseRevision uint64,
	presetID string,
	raw []byte,
) (apply.Result, error) {
	if presetID == "" || presetID == profile.Default {
		if baseRevision == 0 {
			return apply.Result{}, problem.Invalid("base_revision is required")
		}
		return s.Config.PatchOwn(ctx, caller, baseRevision, raw)
	}

	// 1. 校验补丁格式并拒绝秘密占位符。
	patch, err := config.Canonical(raw)
	if err != nil {
		return apply.Result{}, err
	}
	var fields map[string]any
	if err := apply.DecodeConfigObject(patch, &fields); err != nil {
		return apply.Result{}, err
	}
	if err := apply.RejectSecretMarkers(fields); err != nil {
		return apply.Result{}, err
	}

	// 2. 按全局一致的锁顺序非阻塞加锁，避免与排空中的组件管理互等。
	if !catalogLock.TryLock() {
		return apply.Result{}, problem.Precondition("component management is in progress")
	}
	defer catalogLock.Unlock()
	if !instanceLock.TryLock() {
		return apply.Result{}, problem.Precondition("adapter instance management is in progress")
	}
	defer instanceLock.Unlock()
	unlock, acquired := s.Locks.TryLock(caller.PluginID)
	if !acquired {
		return apply.Result{}, problem.Precondition("plugin management is in progress")
	}
	defer unlock()

	// 3. 核对调用方身份、代码配置限制与目标配置方案存在性。
	if s.Projection.CodeConfig(caller.PluginID) != nil {
		return apply.Result{}, apply.ErrCodeComponentConfig
	}
	in, err := s.Config.Catalog.Installed(ctx, caller.PluginID)
	if err != nil {
		return apply.Result{}, err
	}
	if s.Config.PluginSession == nil {
		return apply.Result{}, problem.Unsupported()
	}
	_, activeCaller, online := s.Config.PluginSession(caller.PluginID)
	if (in.Role != component.RolePlugin && in.Role != component.RoleAgent) || !online || activeCaller != caller {
		return apply.Result{}, problem.Denied("config patch requires the active plugin session")
	}
	schema, err := s.ProfileSchema(ctx, caller.PluginID)
	if err != nil {
		return apply.Result{}, err
	}
	if schema == nil {
		return apply.Result{}, problem.Precondition("plugin has no active configuration schema")
	}
	profiles, err := s.ScopedProfiles(ctx, caller.PluginID, schema)
	if err != nil {
		return apply.Result{}, err
	}
	if _, err := profiles.PresetByID(caller.PluginID, presetID); err != nil {
		return apply.Result{}, err
	}

	// 4. 按 Schema 自动将补丁拆分为 Profile 覆盖与默认配置两份，并预先校验全部 Profile 值。
	activeGen, err := s.Store.Component.Active(ctx, caller.PluginID)
	if err != nil {
		return apply.Result{}, err
	}
	current, err := s.Store.Component.CurrentConfig(ctx, caller.PluginID)
	if err != nil {
		return apply.Result{}, err
	}
	if activeGen != caller.GenerationID || (baseRevision != 0 && baseRevision != current.Revision) {
		return apply.Result{}, problem.Precondition("base revision is not the current active configuration")
	}
	var activeObj map[string]any
	if err := apply.DecodeConfigObject([]byte(current.ConfigJSON), &activeObj); err != nil {
		return apply.Result{}, err
	}
	existingOverrides := profiles.Overrides(caller.PluginID)[presetID]
	profileOverrides := map[string]json.RawMessage{}
	defaultPatch := map[string]any{}
	if err := splitPatchBySchema(schema, schema.Fields(), "", fields, activeObj, existingOverrides, profileOverrides, defaultPatch); err != nil {
		return apply.Result{}, err
	}

	// 5. 混合修改先提交基础配置，失败时保留原方案覆盖。
	if len(defaultPatch) == 0 && len(profileOverrides) == 0 {
		return apply.Result{}, problem.Invalid("configuration patch must not be empty")
	}
	var result apply.Result
	if len(defaultPatch) > 0 {
		if baseRevision == 0 {
			return apply.Result{}, problem.Invalid("base_revision is required")
		}
		encoded, err := json.Marshal(defaultPatch)
		if err != nil {
			return apply.Result{}, err
		}
		result, err = s.Config.PatchOwnLocked(ctx, caller, baseRevision, encoded)
		if err != nil || result.State != "applied" {
			return result, err
		}
	}

	// 6. 方案未提交时仅返回基础配置的结果。方案已提交但推送失败时仍报告其路径。
	if len(profileOverrides) == 0 {
		return result, nil
	}
	err = s.ChangeProfileOverrides(ctx, profiles, caller.PluginID, func() error {
		return profiles.UpdatePreset(ctx, caller.PluginID, presetID, profile.PresetPatch{Overrides: profileOverrides})
	})
	var committed *profile.CommittedError
	if err != nil && !errors.As(err, &committed) {
		return result, err
	}
	if len(defaultPatch) == 0 {
		result = apply.Result{State: "applied", Revision: current.Revision}
	}
	for path := range profileOverrides {
		result.ChangedPaths = append(result.ChangedPaths, path)
	}
	slices.Sort(result.ChangedPaths)
	return result, err
}

// splitPatchBySchema 递归拆分补丁对象：标有 profile 的字段写入 profileOverrides，其余写入 defaultPatch。
func splitPatchBySchema(
	schema *configschema.Schema,
	schemaFields []*configschema.Field,
	prefix string,
	patch map[string]any,
	activeObj map[string]any,
	existingOverrides map[string]json.RawMessage,
	profileOverrides map[string]json.RawMessage,
	defaultPatch map[string]any,
) error {
	for key, value := range patch {
		path := key
		if prefix != "" {
			path = prefix + "." + key
		}
		field := findSchemaField(schemaFields, key)
		if field == nil {
			return problem.Invalid(fmt.Sprintf("undeclared configuration field %q", path))
		}
		if field.Profile() {
			encoded, err := encodeProfilePatchValue(field, path, value, activeObj, existingOverrides)
			if err != nil {
				return err
			}
			if value != nil {
				if err := schema.ValidateProfileValue(path, encoded); err != nil {
					return err
				}
			}
			profileOverrides[path] = encoded
			continue
		}
		childPatch, object := value.(map[string]any)
		if field.Type() == configschema.TypeObject && (object || value == nil) {
			items := field.Items()
			// 重置对象时按声明逐层分流，避免删除方案字段继承的基础值。
			if value == nil {
				childPatch = make(map[string]any, len(items))
				for _, child := range items {
					childPatch[child.Name()] = nil
				}
			}
			before := len(profileOverrides)
			childDefault := map[string]any{}
			if err := splitPatchBySchema(schema, items, path, childPatch, activeObj, existingOverrides, profileOverrides, childDefault); err != nil {
				return err
			}
			if value == nil && len(profileOverrides) == before {
				// 纯全局对象仍按整个对象重置。
				defaultPatch[key] = nil
			} else if len(childDefault) > 0 {
				defaultPatch[key] = childDefault
			}
			continue
		}
		defaultPatch[key] = value
	}
	return nil
}

// encodeProfilePatchValue 将单个 Profile 字段补丁编码为完整 JSON；对象类型支持基于当前生效值做局部合并。
func encodeProfilePatchValue(
	field *configschema.Field,
	path string,
	value any,
	activeObj map[string]any,
	existingOverrides map[string]json.RawMessage,
) (json.RawMessage, error) {
	if value == nil {
		return json.RawMessage("null"), nil
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil, problem.Invalid("encode profile patch at " + path + ": " + err.Error())
	}
	if field.Type() != configschema.TypeObject {
		return encoded, nil
	}
	if _, isMap := value.(map[string]any); !isMap {
		return encoded, nil
	}
	baseRaw, err := currentProfileFieldJSON(path, activeObj, existingOverrides)
	if err != nil {
		return nil, fmt.Errorf("encode current profile field %s: %w", path, err)
	}
	if baseRaw == nil {
		return encoded, nil
	}
	merged, err := config.MergePatch(baseRaw, encoded)
	if err != nil {
		return nil, problem.Invalid("merge profile object at " + path + ": " + err.Error())
	}
	return json.RawMessage(merged), nil
}

// currentProfileFieldJSON 读取指定路径在当前 Profile 下已生效的 JSON（优先取已有覆盖，否则取 Active 配置）。
func currentProfileFieldJSON(path string, activeObj map[string]any, existingOverrides map[string]json.RawMessage) ([]byte, error) {
	if existing, ok := existingOverrides[path]; ok && len(existing) > 0 {
		return existing, nil
	}
	var current any = activeObj
	for part := range strings.SplitSeq(path, ".") {
		obj, ok := current.(map[string]any)
		if !ok {
			return nil, nil
		}
		next, exists := obj[part]
		if !exists {
			return nil, nil
		}
		current = next
	}
	return json.Marshal(current)
}

// findSchemaField 按名称在同级 Schema 字段中查找声明。
func findSchemaField(fields []*configschema.Field, name string) *configschema.Field {
	for _, field := range fields {
		if field.Name() == name {
			return field
		}
	}
	return nil
}
