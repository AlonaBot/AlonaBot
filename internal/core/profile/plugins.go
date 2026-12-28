package profile

import (
	"bytes"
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

// Plugin 返回配置文件内的插件开关、允许覆盖的字段与可公开的已保存覆盖。
type Plugin struct {
	PluginID  string                     `json:"plugin_id"`
	Enabled   bool                       `json:"enabled"`
	Fields    []string                   `json:"fields"`
	Overrides map[string]json.RawMessage `json:"overrides"`
	Invalid   []Invalid                  `json:"invalid"`
}

// PluginPatch 同时编辑插件开关与字段覆盖；JSON null 删除覆盖。
type PluginPatch struct {
	Enabled   *bool                      `json:"enabled"`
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

// Overrides 返回全部配置文件中仍符合 Active schema 的覆盖值副本。
func (s *Service) Overrides(pluginID string) map[string]map[string]json.RawMessage {
	return effectiveOverrides(s.schemas[pluginID], pluginID, s.snapshot.Overrides)
}

// effectiveOverrides 投影指定插件实际下发的非默认配置文件覆盖，省略空配置文件。
func effectiveOverrides(schema *configschema.Schema, pluginID string, rows []profile.Override) map[string]map[string]json.RawMessage {
	result := map[string]map[string]json.RawMessage{}
	for _, row := range rows {
		value := json.RawMessage(row.Value)
		if row.PluginID != pluginID || row.ProfileID == Default || invalidReason(schema, row.Path, value) != "" {
			continue
		}
		if result[row.ProfileID] == nil {
			result[row.ProfileID] = map[string]json.RawMessage{}
		}
		result[row.ProfileID][row.Path] = bytes.Clone(value)
	}
	return result
}

// OverrideValidator 绑定当前 Schema，返回只读取候选覆盖行的插件预算校验回调。
func OverrideValidator(pluginID string, schema *configschema.Schema) profile.OverrideValidator {
	return func(rows []profile.Override) error {
		return checkOverridesLimit(effectiveOverrides(schema, pluginID, rows))
	}
}

// validateCopiedOverrides 按插件校验事务中实际复制后的覆盖全集。
func (s *Service) validateCopiedOverrides(rows []profile.Override) error {
	byPlugin := make(map[string][]profile.Override)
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

// Plugins 列出已安装插件与 Agent，另列失效覆盖；秘密及 schema 不可用时的原值不公开。
func (s *Service) Plugins(id string) ([]Plugin, error) {
	if _, err := s.find(id); err != nil {
		return nil, err
	}

	result := []Plugin{}
	for _, in := range s.installs {
		if in.Uninstalled || in.Role != component.RolePlugin && in.Role != component.RoleAgent {
			continue
		}
		plugin := Plugin{PluginID: in.PluginID, Enabled: s.PluginEnabled(id, in.PluginID), Fields: []string{}, Overrides: map[string]json.RawMessage{}, Invalid: []Invalid{}}
		if schema := s.schemas[in.PluginID]; schema != nil {
			plugin.Fields = schema.ProfilePaths()
		}

		if id != Default {
			for _, row := range s.snapshot.Overrides {
				if row.ProfileID == id && row.PluginID == in.PluginID {
					value := json.RawMessage(row.Value)
					if s.publicOverride(in.PluginID, row.Path) {
						plugin.Overrides[row.Path] = value
					}
					if reason := invalidReason(s.schemas[in.PluginID], row.Path, value); reason != "" {
						plugin.Invalid = append(plugin.Invalid, Invalid{row.Path, reason})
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

// PatchPlugin 校验新值并原子提交开关与覆盖；更新后的插件覆盖集合超限时回滚。
func (s *Service) PatchPlugin(ctx context.Context, id, pluginID string, patch PluginPatch) error {
	if _, err := s.find(id); err != nil {
		return err
	}
	if _, err := s.plugin(pluginID); err != nil {
		return err
	}
	if id == Default && len(patch.Overrides) > 0 {
		return invalid("default overrides must be edited through pending config")
	}

	// 1. null 允许移除已失效的旧字段；新覆盖必须按 Active schema 校验。
	schema := s.schemas[pluginID]
	normalized := make(map[string]json.RawMessage, len(patch.Overrides))
	for path, value := range patch.Overrides {
		if !bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			if schema == nil {
				return invalid("profile validation failed at " + path + ": active schema is unavailable")
			}
			if err := schema.ValidateProfileValue(path, value); err != nil {
				return err
			}
		}
		var compact bytes.Buffer
		if err := json.Compact(&compact, value); err != nil {
			return err
		}
		normalized[path] = compact.Bytes()
	}

	// 2. 与开关一起提交覆盖，并在事务内校验插件的完整有效集合。
	if err := s.opt.Store.Profile.PatchPlugin(ctx, id, pluginID, patch.Enabled, normalized, OverrideValidator(pluginID, schema)); err != nil {
		return err
	}

	// 3. 刷新读快照，保留已提交写入的状态。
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

// Prune 删除此快照中失效的覆盖，提交后的刷新失败仍返回已删除路径。
func (s *Service) Prune(ctx context.Context, id, pluginID string) ([]string, error) {
	plugins, err := s.Plugins(id)
	if err != nil {
		return nil, err
	}
	if _, err := s.plugin(pluginID); err != nil {
		return nil, err
	}
	removed := []string{}
	values := map[string]json.RawMessage{}
	for _, plugin := range plugins {
		if plugin.PluginID == pluginID {
			for _, item := range plugin.Invalid {
				removed = append(removed, item.Path)
				values[item.Path] = json.RawMessage("null")
			}
		}
	}
	if err := s.opt.Store.Profile.PatchPlugin(ctx, id, pluginID, nil, values, nil); err != nil {
		return nil, err
	}
	return removed, s.refreshAfterCommit(ctx)
}
