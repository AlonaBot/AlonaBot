package profile

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/AlonaBot/AlonaBot/contracts/configschema"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/core/state/profile"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
	"google.golang.org/protobuf/proto"
)

// Invalid 定位插件更新后失效的覆盖；原值留在状态库供清理。
type Invalid struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

// Plugin 返回配置文件内的组件启停状态与绑定的配置方案 ID。
type Plugin struct {
	PluginID string `json:"plugin_id"`
	Enabled  bool   `json:"enabled"`
	PresetID string `json:"preset_id"`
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

// OverrideValidator 绑定当前 Schema，按事务中的覆盖和绑定校验下发预算。
func OverrideValidator(pluginID string, schema *configschema.Schema) profile.OverrideValidator {
	return func(rows []profile.PresetOverride, bindings []profile.Plugin) error {
		_, err := overrideRequest(pluginID, effectiveOverrides(schema, pluginID, rows), bindings)
		return err
	}
}

// validateCopiedOverrides 按插件校验事务中实际覆盖全集。
func (s *Service) validateCopiedOverrides(rows []profile.PresetOverride, bindings []profile.Plugin) error {
	byPlugin := make(map[string][]profile.PresetOverride)
	for _, row := range rows {
		byPlugin[row.PluginID] = append(byPlugin[row.PluginID], row)
	}
	for pluginID, schema := range s.schemas {
		if err := OverrideValidator(pluginID, schema)(byPlugin[pluginID], bindings); err != nil {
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

// Plugins 列出已安装插件与 Agent 在该配置文件下的启停状态与方案绑定。
func (s *Service) Plugins(id string) ([]Plugin, error) {
	if _, err := s.find(id); err != nil {
		return nil, err
	}

	result := []Plugin{}
	for _, in := range s.installs {
		if in.Uninstalled || in.Role != component.RolePlugin && in.Role != component.RoleAgent {
			continue
		}
		result = append(result, Plugin{
			PluginID: in.PluginID,
			Enabled:  s.PluginEnabled(id, in.PluginID),
			PresetID: s.PluginPresetID(id, in.PluginID),
		})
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

	// 1. 在管理锁保护的快照上确定目标，显式绑定优先于原有方案。
	row := profile.Plugin{ProfileID: id, PluginID: pluginID, Enabled: s.PluginEnabled(id, pluginID), PresetID: s.PluginPresetID(id, pluginID)}
	if patch.Enabled != nil {
		row.Enabled = *patch.Enabled
	}
	if patch.PresetID != nil {
		row.PresetID = *patch.PresetID
		if row.PresetID == Default {
			row.PresetID = ""
		}
		if row.PresetID != "" {
			if _, err := s.findPreset(pluginID, row.PresetID); err != nil {
				return err
			}
		}
	}

	// 2. 兼容直接提交覆盖的请求，首次写入时为该配置文件创建方案。
	values, err := s.normalizeOverrides(pluginID, patch.Overrides)
	if err != nil {
		return err
	}
	var create *profile.Preset
	if len(values) > 0 && row.PresetID == "" {
		row.PresetID = rand.Text()
		create = &profile.Preset{PluginID: pluginID, ID: row.PresetID, Name: s.nextUniquePresetName(pluginID, prof.Name)}
	}

	// 3. 提交后只刷新一次，事务失败时保留原快照。
	var validate profile.OverrideValidator
	if patch.PresetID != nil || len(values) > 0 {
		validate = OverrideValidator(pluginID, s.schemas[pluginID])
	}
	if err := s.opt.Store.Profile.PatchPlugin(ctx, row, create, values, validate); err != nil {
		return err
	}
	return s.refreshAfterCommit(ctx)
}

// overrideRequest 将有效覆盖按配置文件展开，保留未绑定方案供 SDK 按方案 ID 读取。
func overrideRequest(pluginID string, presets map[string]map[string]json.RawMessage, bindings []profile.Plugin) (*pb.ProfileSetOverridesRequest, error) {
	// 1. 共享方案按配置文件展开一次，空方案也要传递绑定，供首次写入定位。
	unbound := maps.Clone(presets)
	byProfile := make(map[string]map[string]json.RawMessage)
	index := &pb.ConfigPresets{Bindings: make(map[string]string)}
	for _, row := range bindings {
		if row.PluginID != pluginID || row.PresetID == "" {
			continue
		}
		index.Bindings[row.ProfileID] = row.PresetID
		delete(unbound, row.PresetID)
		if len(presets[row.PresetID]) > 0 {
			byProfile[row.ProfileID] = presets[row.PresetID]
		}
	}

	// 2. 共享方案展开后可能超出单帧预算，按实际下发载荷校验。
	raw, err := json.Marshal(byProfile)
	if err != nil {
		return nil, err
	}
	if len(unbound) > 0 {
		other, err := json.Marshal(unbound)
		if err != nil {
			return nil, err
		}
		index.UnboundOverridesJson = string(other)
	}
	request := &pb.ProfileSetOverridesRequest{ProfileOverridesJson: string(raw), ConfigPresets: index}
	if proto.Size(request) > wire.MaxFrame {
		return nil, &validate.Error{Code: pb.ErrorCode_ERROR_CODE_RESOURCE_EXHAUSTED, Message: "profile overrides exceed the frame limit"}
	}
	return request, nil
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
