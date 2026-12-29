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

// PatchOwnConfig 按目标 Profile 应用插件自身的配置补丁。
// profileID 为空或 "default" 时直接修改默认配置；为其他配置文件 ID 时按 Schema 自动分流：
// 标有 profile 的非密钥字段写入该配置文件覆盖并即时推送，其余全局字段路由到默认配置。
func (s *Editor) PatchOwnConfig(
	ctx context.Context,
	catalogLock, instanceLock *sync.Mutex,
	caller router.Caller,
	baseRevision uint64,
	profileID string,
	raw []byte,
) (apply.Result, error) {
	if profileID == "" || profileID == profile.Default {
		if baseRevision == 0 {
			return apply.Result{}, problem.Invalid("base_revision is required")
		}
		return s.Config.PatchOwn(ctx, caller, baseRevision, raw)
	}

	// 1. 校验补丁格式、拒绝空补丁和秘密占位符。
	patch, err := config.Canonical(raw)
	if err != nil {
		return apply.Result{}, err
	}
	var fields map[string]any
	if err := apply.DecodeConfigObject(patch, &fields); err != nil {
		return apply.Result{}, err
	}
	if len(fields) == 0 {
		return apply.Result{}, problem.Invalid("configuration patch must not be empty")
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

	// 3. 核对调用方身份、代码配置限制与目标配置文件存在性。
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
	if _, err := profiles.PresetByID(caller.PluginID, profileID); err != nil {
		return apply.Result{}, err
	}

	// 4. 按 Schema 自动将补丁拆分为 Profile 覆盖与默认配置两份，并预先校验全部 Profile 值。
	activeGen, err := s.Store.Component.Active(ctx, caller.PluginID)
	if err != nil {
		return apply.Result{}, err
	}
	if activeGen == "" {
		return apply.Result{}, problem.Precondition("plugin has no active generation")
	}
	activeRaw, err := s.Store.Component.EffectiveGenerationConfig(ctx, activeGen)
	if err != nil {
		return apply.Result{}, err
	}
	var activeObj map[string]any
	if err := json.Unmarshal([]byte(activeRaw), &activeObj); err != nil {
		return apply.Result{}, err
	}
	existingOverrides := profiles.Overrides(caller.PluginID)[profileID]
	profileOverrides := map[string]json.RawMessage{}
	defaultPatch := map[string]any{}
	if err := splitPatchBySchema(schema, schema.Fields(), "", fields, activeObj, existingOverrides, profileOverrides, defaultPatch); err != nil {
		return apply.Result{}, err
	}

	// 5. 混合修改时先提交默认配置热更新；失败时不触碰 Profile 覆盖。
	result := apply.Result{State: "applied"}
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

	// 6. 原子写入并立即推送目标配置方案的覆盖变更。
	if len(profileOverrides) > 0 {
		err := s.ChangeProfileOverrides(ctx, profiles, caller.PluginID, func() error {
			return profiles.UpdatePreset(ctx, caller.PluginID, profileID, profile.PresetPatch{Overrides: profileOverrides})
		})
		if err != nil {
			var committed *profile.CommittedError
			if errors.As(err, &committed) || result.Revision != 0 {
				return result, err
			}
			return apply.Result{}, err
		}
		changed := make([]string, 0, len(profileOverrides))
		for path := range profileOverrides {
			changed = append(changed, path)
		}
		slices.Sort(changed)
		for _, path := range changed {
			if !slices.Contains(result.ChangedPaths, path) {
				result.ChangedPaths = append(result.ChangedPaths, path)
			}
		}
	}
	return result, nil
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
		if field.Type() == configschema.TypeObject {
			if childPatch, ok := value.(map[string]any); ok {
				childDefault := map[string]any{}
				if err := splitPatchBySchema(schema, field.Items(), path, childPatch, activeObj, existingOverrides, profileOverrides, childDefault); err != nil {
					return err
				}
				if len(childDefault) > 0 {
					defaultPatch[key] = childDefault
				}
				continue
			}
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
	baseRaw, ok := currentProfileFieldJSON(path, activeObj, existingOverrides)
	if !ok {
		return encoded, nil
	}
	merged, err := config.MergePatch(baseRaw, encoded)
	if err != nil {
		return nil, problem.Invalid("merge profile object at " + path + ": " + err.Error())
	}
	return json.RawMessage(merged), nil
}

// currentProfileFieldJSON 读取指定路径在当前 Profile 下已生效的 JSON（优先取已有覆盖，否则取 Active 配置）。
func currentProfileFieldJSON(path string, activeObj map[string]any, existingOverrides map[string]json.RawMessage) ([]byte, bool) {
	if existing, ok := existingOverrides[path]; ok && len(existing) > 0 {
		return existing, true
	}
	var current any = activeObj
	for part := range strings.SplitSeq(path, ".") {
		obj, ok := current.(map[string]any)
		if !ok {
			return nil, false
		}
		next, exists := obj[part]
		if !exists {
			return nil, false
		}
		current = next
	}
	raw, err := json.Marshal(current)
	if err != nil {
		return nil, false
	}
	return raw, true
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
