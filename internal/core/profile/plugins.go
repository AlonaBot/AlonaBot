package profile

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/AlonaBot/AlonaBot/contracts/configschema"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/core/state/profile"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
)

// Invalid 定位插件更新后失效的覆盖；原值留在状态库供清理。
type Invalid struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

// Plugin 返回配置文件内的插件开关、绑定的配置方案、允许覆盖的字段与当前方案的公开覆盖。
type Plugin struct {
	PluginID          string                     `json:"plugin_id"`
	Enabled           bool                       `json:"enabled"`
	PresetID          string                     `json:"preset_id"`
	PresetName        string                     `json:"preset_name"`
	PresetSharedCount int                        `json:"preset_shared_count"`
	Fields            []string                   `json:"fields"`
	Overrides         map[string]json.RawMessage `json:"overrides"`
	Invalid           []Invalid                  `json:"invalid"`
}

// PluginPatch 同时编辑插件开关、所选配置方案及兼容性的直接字段覆盖；JSON null 删除覆盖。
type PluginPatch struct {
	Enabled   *bool                      `json:"enabled"`
	PresetID  *string                    `json:"preset_id"`
	Overrides map[string]json.RawMessage `json:"overrides"`
}

// invalidReason 返回覆盖与当前 Schema 不符的原因，空串表示覆盖有效。
func invalidReason(schema *configschema.Schema, path string, value json.RawMessage) string {
	if schema == nil {
		return "schema unavailable"
	}
	if !slices.Contains(schema.ProfilePaths(), path) {
		return "unmarked"
	}
	if err := schema.ValidateProfileValue(path, value); err != nil {
		return "type"
	}
	return ""
}

// Overrides 返回指定插件全部组件配置方案中仍符合 Active schema 的覆盖值副本（按 presetID 索引）。
func (s *Service) Overrides(pluginID string) map[string]map[string]json.RawMessage {
	return effectiveOverrides(s.schemas[pluginID], pluginID, s.snapshot.PresetOverrides)
}

// effectiveOverrides 投影指定插件实际下发的方案覆盖，省略空方案。
func effectiveOverrides(schema *configschema.Schema, pluginID string, rows []profile.PresetOverride) map[string]map[string]json.RawMessage {
	result := map[string]map[string]json.RawMessage{}
	for _, row := range rows {
		value := json.RawMessage(row.Value)
		if row.PluginID != pluginID || row.PresetID == "" || row.PresetID == Default || invalidReason(schema, row.Path, value) != "" {
			continue
		}
		if result[row.PresetID] == nil {
			result[row.PresetID] = map[string]json.RawMessage{}
		}
		result[row.PresetID][row.Path] = append(json.RawMessage(nil), value...)
	}
	return result
}

// OverrideValidator 绑定当前 Schema，返回只读取候选方案覆盖行的插件预算校验回调。
func OverrideValidator(pluginID string, schema *configschema.Schema) profile.OverrideValidator {
	return func(rows []profile.PresetOverride) error {
		return checkOverridesLimit(effectiveOverrides(schema, pluginID, rows))
	}
}

// validateCopiedOverrides 按插件校验事务中实际覆盖全集。
func (s *Service) validateCopiedOverrides(rows []profile.PresetOverride) error {
	byPlugin := make(map[string][]profile.PresetOverride)
	for _, row := range rows {
		byPlugin[row.PluginID] = append(byPlugin[row.PluginID], row)
	}
	for pluginID, schema := range s.schemas {
		if err := OverrideValidator(pluginID, schema)(byPlugin[pluginID]); err != nil {
			return fmt.Errorf("validate copied overrides for %s: %w", pluginID, err)
		}
	}
	return nil
}

// IsAgent 判断已安装组件是否是 Agent。
func (s *Service) IsAgent(pluginID string) bool {
	in, err := s.plugin(pluginID)
	return err == nil && in.Role == component.RoleAgent
}

// PluginEnabled 读取已选配置文件的独立开关，缺省启用。
func (s *Service) PluginEnabled(id, pluginID string) bool {
	for _, row := range s.snapshot.Plugins {
		if row.ProfileID == id && row.PluginID == pluginID {
			return row.Enabled
		}
	}
	return true
}

// Plugins 列出已安装插件与 Agent 的启停、所选配置方案及方案覆盖摘要；秘密及 schema 不可用时的原值不公开。
func (s *Service) Plugins(id string) ([]Plugin, error) {
	if _, err := s.find(id); err != nil {
		return nil, err
	}

	result := []Plugin{}
	for _, in := range s.installs {
		if in.Uninstalled || in.Role != component.RolePlugin && in.Role != component.RoleAgent {
			continue
		}
		plugin := Plugin{
			PluginID:  in.PluginID,
			Enabled:   s.PluginEnabled(id, in.PluginID),
			Fields:    []string{},
			Overrides: map[string]json.RawMessage{},
			Invalid:   []Invalid{},
		}
		if schema := s.schemas[in.PluginID]; schema != nil {
			plugin.Fields = schema.ProfilePaths()
		}

		if presetID := s.PluginPresetID(id, in.PluginID); presetID != "" {
			plugin.PresetID = presetID
			if row, err := s.findPreset(in.PluginID, presetID); err == nil {
				plugin.PresetName = row.Name
			}
			plugin.PresetSharedCount = len(s.PresetProfileIDs(in.PluginID, presetID))
			for _, ov := range s.snapshot.PresetOverrides {
				if ov.PluginID == in.PluginID && ov.PresetID == presetID {
					value := json.RawMessage(ov.Value)
					if s.publicOverride(in.PluginID, ov.Path) {
						plugin.Overrides[ov.Path] = value
					}
					if reason := invalidReason(s.schemas[in.PluginID], ov.Path, value); reason != "" {
						plugin.Invalid = append(plugin.Invalid, Invalid{ov.Path, reason})
					}
				}
			}
		}

		slices.SortFunc(plugin.Invalid, func(a, b Invalid) int { return cmp.Compare(a.Path, b.Path) })
		result = append(result, plugin)
	}
	return result, nil
}

// publicOverride 按配置 Schema 隐藏覆盖值中的秘密字段，保留公开内容。
func (s *Service) publicOverride(pluginID, path string) bool {
	schema := s.schemas[pluginID]
	if schema == nil {
		return false
	}
	parts := strings.Split(path, ".")
	for _, secret := range schema.SecretPaths() {
		n := min(len(parts), len(secret))
		matches := true
		for i := range n {
			if secret[i] != "*" && secret[i] != parts[i] {
				matches = false
				break
			}
		}
		if matches {
			return false // 整项隐藏，避免复合值或旧子路径绕过秘密保护。
		}
	}
	return true
}

// PatchPlugin 校验并提交配置文件的插件开关、配置方案绑定及兼容性的直接覆盖写入。
func (s *Service) PatchPlugin(ctx context.Context, id, pluginID string, patch PluginPatch) error {
	prof, err := s.find(id)
	if err != nil {
		return err
	}
	if _, err := s.plugin(pluginID); err != nil {
		return err
	}
	if id == Default && len(patch.Overrides) > 0 {
		return invalid("default overrides must be edited through pending config")
	}

	// 1. 校验显式绑定的配置方案 ID（空串或 "default" 表示使用默认方案）。
	var targetPreset *string
	if patch.PresetID != nil {
		normalizedID := *patch.PresetID
		if normalizedID == Default {
			normalizedID = ""
		}
		if normalizedID != "" {
			if _, err := s.findPreset(pluginID, normalizedID); err != nil {
				return err
			}
		}
		targetPreset = &normalizedID
	}

	// 2. 更新开关或方案绑定。
	if patch.Enabled != nil || targetPreset != nil {
		if err := s.opt.Store.Profile.PatchPlugin(ctx, id, pluginID, patch.Enabled, targetPreset); err != nil {
			return err
		}
	}

	// 3. 兼容直接提交 overrides 的入口：写入当前绑定方案，未绑定时自动按配置文件名创建并绑定。
	if len(patch.Overrides) > 0 {
		presetID := s.PluginPresetID(id, pluginID)
		if targetPreset != nil {
			presetID = *targetPreset
		}
		if presetID == "" {
			name := s.nextUniquePresetName(pluginID, prof.Name)
			created, err := s.CreatePreset(ctx, pluginID, name, "", patch.Overrides)
			if err != nil {
				return err
			}
			boundID := created.ID
			if err := s.opt.Store.Profile.PatchPlugin(ctx, id, pluginID, nil, &boundID); err != nil {
				return err
			}
		} else {
			if err := s.UpdatePreset(ctx, pluginID, presetID, PresetPatch{Overrides: patch.Overrides}); err != nil {
				return err
			}
		}
	}

	// 4. 刷新读快照，保留已提交写入的状态。
	return s.refreshAfterCommit(ctx)
}

// checkOverridesLimit 用下发 JSON 的完整字节数校验一个插件的覆盖预算。
func checkOverridesLimit(all map[string]map[string]json.RawMessage) error {
	raw, err := json.Marshal(all)
	if err != nil {
		return err
	}
	if len(raw) > wire.MaxFrame {
		return &validate.Error{Code: pb.ErrorCode_ERROR_CODE_RESOURCE_EXHAUSTED, Message: "profile overrides exceed the frame limit"}
	}
	return nil
}

// Prune 删除当前配置文件绑定方案中已失效的覆盖；使用默认方案时无操作。
func (s *Service) Prune(ctx context.Context, id, pluginID string) ([]string, error) {
	if _, err := s.find(id); err != nil {
		return nil, err
	}
	if _, err := s.plugin(pluginID); err != nil {
		return nil, err
	}
	presetID := s.PluginPresetID(id, pluginID)
	if presetID == "" {
		return []string{}, nil
	}
	return s.PrunePreset(ctx, pluginID, presetID)
}
