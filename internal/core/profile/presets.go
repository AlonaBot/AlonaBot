package profile

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"slices"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/state/profile"
)

// Preset 描述组件级独立配置方案及其公开覆盖、失效项与引用它的配置文件 ID 列表。
type Preset struct {
	ID         string                     `json:"id"`
	PluginID   string                     `json:"plugin_id"`
	Name       string                     `json:"name"`
	Overrides  map[string]json.RawMessage `json:"overrides"`
	Invalid    []Invalid                  `json:"invalid"`
	ProfileIDs []string                   `json:"profile_ids"`
}

// PresetPatch 描述对组件配置方案的重命名与局部覆盖更新；JSON null 删除对应字段覆盖。
type PresetPatch struct {
	Name      *string                    `json:"name"`
	Overrides map[string]json.RawMessage `json:"overrides"`
}

// findPreset 按组件 ID 与方案 ID 查找配置方案，缺失时返回 NOT_FOUND。
func (s *Service) findPreset(pluginID, presetID string) (profile.Preset, error) {
	for _, item := range s.snapshot.Presets {
		if item.PluginID == pluginID && item.ID == presetID {
			return item, nil
		}
	}
	return profile.Preset{}, &validate.Error{Code: pb.ErrorCode_ERROR_CODE_NOT_FOUND, Message: "plugin preset not found: " + presetID}
}

// uniquePresetName 检查同一组件内配置方案名称是否重复。
func (s *Service) uniquePresetName(pluginID, name, except string) error {
	for _, item := range s.snapshot.Presets {
		if item.PluginID == pluginID && item.Name == name && item.ID != except {
			return &validate.Error{Code: pb.ErrorCode_ERROR_CODE_ALREADY_EXISTS, Message: "preset name already exists"}
		}
	}
	return nil
}

// nextUniquePresetName 沿用已校验的配置文件名，重名时为序号留出字符空间。
func (s *Service) nextUniquePresetName(pluginID, base string) string {
	if s.uniquePresetName(pluginID, base, "") == nil {
		return base
	}
	name := []rune(base)
	for suffix := 2; ; suffix++ {
		number := fmt.Sprintf(" (%d)", suffix)
		candidate := string(name[:min(len(name), maxNameRunes-len(number))]) + number
		if s.uniquePresetName(pluginID, candidate, "") == nil {
			return candidate
		}
	}
}

// PluginPresetID 返回指定配置文件为组件绑定的有效配置方案 ID；使用基础配置时返回空串。
func (s *Service) PluginPresetID(profileID, pluginID string) string {
	for _, row := range s.snapshot.Plugins {
		if row.ProfileID == profileID && row.PluginID == pluginID {
			return row.PresetID
		}
	}
	return ""
}

// PresetBindings 返回组件的非默认方案绑定，用于判断复制和删除配置文件后需要通知哪些组件。
func (s *Service) PresetBindings(pluginID string) map[string]string {
	bindings := make(map[string]string)
	for _, row := range s.snapshot.Plugins {
		if row.PluginID == pluginID && row.PresetID != "" {
			bindings[row.ProfileID] = row.PresetID
		}
	}
	return bindings
}

// PresetProfileIDs 返回所有正在引用指定组件配置方案的配置文件 ID。
func (s *Service) PresetProfileIDs(pluginID, presetID string) []string {
	if presetID == "" || presetID == Default {
		return nil
	}
	var ids []string
	for _, p := range s.snapshot.Profiles {
		if s.PluginPresetID(p.ID, pluginID) == presetID {
			ids = append(ids, p.ID)
		}
	}
	return ids
}

// PresetByID 读取单个配置方案的公开视图。
func (s *Service) PresetByID(pluginID, presetID string) (Preset, error) {
	if _, err := s.plugin(pluginID); err != nil {
		return Preset{}, err
	}
	row, err := s.findPreset(pluginID, presetID)
	if err != nil {
		return Preset{}, err
	}
	return s.projectPreset(row), nil
}

// Presets 按创建顺序列出指定组件的全部配置方案，包含公开覆盖、失效项与引用的配置文件 ID。
func (s *Service) Presets(pluginID string) ([]Preset, error) {
	if _, err := s.plugin(pluginID); err != nil {
		return nil, err
	}
	result := []Preset{}
	for _, row := range s.snapshot.Presets {
		if row.PluginID != pluginID {
			continue
		}
		result = append(result, s.projectPreset(row))
	}
	return result, nil
}

// AllPresets 列出全部已安装组件的命名配置方案，供批量查询使用。
func (s *Service) AllPresets() []Preset {
	installed := make(map[string]bool, len(s.installs))
	for _, in := range s.installs {
		if !in.Uninstalled {
			installed[in.PluginID] = true
		}
	}
	result := []Preset{}
	for _, row := range s.snapshot.Presets {
		if !installed[row.PluginID] {
			continue
		}
		result = append(result, s.projectPreset(row))
	}
	return result
}

// projectPreset 将持久化方案行投影为含公开覆盖、失效项与引用配置文件 ID 的视图。
func (s *Service) projectPreset(row profile.Preset) Preset {
	profileIDs := s.PresetProfileIDs(row.PluginID, row.ID)
	if profileIDs == nil {
		profileIDs = []string{}
	}
	preset := Preset{
		ID:         row.ID,
		PluginID:   row.PluginID,
		Name:       row.Name,
		Overrides:  map[string]json.RawMessage{},
		Invalid:    []Invalid{},
		ProfileIDs: profileIDs,
	}
	for _, ov := range s.snapshot.PresetOverrides {
		if ov.PluginID == row.PluginID && ov.PresetID == row.ID {
			value := json.RawMessage(ov.Value)
			if s.publicOverride(row.PluginID, ov.Path) {
				preset.Overrides[ov.Path] = value
			}
			if reason := invalidReason(s.schemas[row.PluginID], ov.Path, value); reason != "" {
				preset.Invalid = append(preset.Invalid, Invalid{ov.Path, reason})
			}
		}
	}
	slices.SortFunc(preset.Invalid, func(a, b Invalid) int { return cmp.Compare(a.Path, b.Path) })
	return preset
}

// normalizeOverrides 校验并压缩一组配置方案覆盖值；JSON null 允许清除已失效的旧路径。
func (s *Service) normalizeOverrides(pluginID string, overrides map[string]json.RawMessage) (map[string]json.RawMessage, error) {
	schema := s.schemas[pluginID]
	normalized := make(map[string]json.RawMessage, len(overrides))
	for path, value := range overrides {
		if !bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			if schema == nil {
				return nil, invalid("profile validation failed at " + path + ": active schema is unavailable")
			}
			if err := schema.ValidateProfileValue(path, value); err != nil {
				return nil, err
			}
		}
		var compact bytes.Buffer
		if err := json.Compact(&compact, value); err != nil {
			return nil, invalid("profile validation failed at " + path + ": " + err.Error())
		}
		normalized[path] = compact.Bytes()
	}
	return normalized, nil
}

// CreatePreset 为组件创建新的命名配置方案，可选从已有方案复制并叠加初始覆盖值。
func (s *Service) CreatePreset(ctx context.Context, pluginID, name, copyFrom string, initial map[string]json.RawMessage) (Preset, error) {
	if _, err := s.plugin(pluginID); err != nil {
		return Preset{}, err
	}
	name, err := validName(name)
	if err != nil {
		return Preset{}, err
	}
	if err := s.uniquePresetName(pluginID, name, ""); err != nil {
		return Preset{}, err
	}
	if copyFrom == Default {
		copyFrom = ""
	}
	if copyFrom != "" {
		if _, err := s.findPreset(pluginID, copyFrom); err != nil {
			return Preset{}, err
		}
	}
	normalized, err := s.normalizeOverrides(pluginID, initial)
	if err != nil {
		return Preset{}, err
	}

	row := profile.Preset{PluginID: pluginID, ID: rand.Text(), Name: name}
	if err := s.opt.Store.Profile.CreatePreset(ctx, row, copyFrom, normalized, OverrideValidator(pluginID, s.schemas[pluginID])); err != nil {
		return Preset{}, err
	}
	refreshErr := s.refreshAfterCommit(ctx)
	return Preset{ID: row.ID, PluginID: row.PluginID, Name: row.Name, Overrides: map[string]json.RawMessage{}, Invalid: []Invalid{}, ProfileIDs: []string{}}, refreshErr
}

// UpdatePreset 重命名指定配置方案和/或局部更新其字段覆盖。
func (s *Service) UpdatePreset(ctx context.Context, pluginID, presetID string, patch PresetPatch) error {
	if _, err := s.plugin(pluginID); err != nil {
		return err
	}
	if presetID == "" || presetID == Default {
		return invalid("default configuration must be edited through pending config")
	}
	if _, err := s.findPreset(pluginID, presetID); err != nil {
		return err
	}
	var name *string
	if patch.Name != nil {
		trimmed, err := validName(*patch.Name)
		if err != nil {
			return err
		}
		if err := s.uniquePresetName(pluginID, trimmed, presetID); err != nil {
			return err
		}
		name = &trimmed
	}
	normalized, err := s.normalizeOverrides(pluginID, patch.Overrides)
	if err != nil {
		return err
	}
	if err := s.opt.Store.Profile.UpdatePreset(ctx, pluginID, presetID, name, normalized, OverrideValidator(pluginID, s.schemas[pluginID])); err != nil {
		return err
	}
	return s.refreshAfterCommit(ctx)
}

// DeletePreset 删除指定配置方案，并将所有引用它的配置文件自动回退至默认方案。
func (s *Service) DeletePreset(ctx context.Context, pluginID, presetID string) error {
	if _, err := s.plugin(pluginID); err != nil {
		return err
	}
	if presetID == "" || presetID == Default {
		return invalid("default configuration cannot be deleted")
	}
	if _, err := s.findPreset(pluginID, presetID); err != nil {
		return err
	}
	if err := s.opt.Store.Profile.DeletePreset(ctx, pluginID, presetID); err != nil {
		return err
	}
	return s.refreshAfterCommit(ctx)
}

// PrunePreset 清除指定配置方案中已失效的字段覆盖。
func (s *Service) PrunePreset(ctx context.Context, pluginID, presetID string) ([]string, error) {
	preset, err := s.PresetByID(pluginID, presetID)
	if err != nil {
		return nil, err
	}
	removed := []string{}
	values := map[string]json.RawMessage{}
	for _, item := range preset.Invalid {
		removed = append(removed, item.Path)
		values[item.Path] = json.RawMessage("null")
	}
	if len(values) == 0 {
		return removed, nil
	}
	if err := s.opt.Store.Profile.UpdatePreset(ctx, pluginID, presetID, nil, values, nil); err != nil {
		return nil, err
	}
	return removed, s.refreshAfterCommit(ctx)
}
