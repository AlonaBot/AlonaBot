package migration

import (
	"cmp"
	"fmt"
	"log/slog"
	"slices"

	"gorm.io/gorm"
)

// 版本 8 沿用原配置文件 ID 作为组件内的方案 ID，覆盖值保留原始 JSON。
type legacyProfileOverride struct {
	PluginID, ProfileID, Path, Value string
}

// TableName 指定版本 7 的配置文件覆盖表。
func (legacyProfileOverride) TableName() string { return "profile_override" }

type pluginPreset struct {
	PluginID, ID, Name string
	PresetSeq          int64
}

// TableName 指定版本 8 的组件配置方案表。
func (pluginPreset) TableName() string { return "plugin_preset" }

type presetOverride struct {
	PluginID, PresetID, Path, Value string
}

// TableName 指定版本 8 的方案覆盖表。
func (presetOverride) TableName() string { return "plugin_preset_override" }

type presetBinding struct {
	ProfileID string `gorm:"primaryKey"`
	PluginID  string `gorm:"primaryKey"`
	Enabled   bool
	PresetID  string
}

// TableName 指定版本 8 的配置文件组件绑定表。
func (presetBinding) TableName() string { return "profile_plugin" }

// migratePluginPresets 在迁移事务中为有覆盖的组件和配置文件创建方案，保留原有启用状态。
func migratePluginPresets(tx *gorm.DB) ([]slog.Attr, error) {
	// 1. 配置文件名称在旧表中唯一，按组件和配置文件 ID 确定方案顺序。
	var profiles []layoutProfile
	if err := tx.Find(&profiles).Error; err != nil {
		return nil, fmt.Errorf("read profiles: %w", err)
	}
	names := make(map[string]string, len(profiles))
	for _, row := range profiles {
		names[row.ID] = row.Name
	}
	var rows []legacyProfileOverride
	if err := tx.Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("read profile overrides: %w", err)
	}
	slices.SortFunc(rows, func(a, b legacyProfileOverride) int {
		return cmp.Or(cmp.Compare(a.PluginID, b.PluginID), cmp.Compare(a.ProfileID, b.ProfileID))
	})

	// 2. 每组只创建一次方案和绑定。旧表未记录开关时，组件默认启用。
	var preset pluginPreset
	for _, row := range rows {
		if row.ProfileID == "default" {
			continue
		}
		if preset.PluginID != row.PluginID || preset.ID != row.ProfileID {
			if preset.PluginID != row.PluginID {
				preset.PresetSeq = 0
			}
			preset.PluginID, preset.ID, preset.Name = row.PluginID, row.ProfileID, names[row.ProfileID]
			preset.PresetSeq++
			if err := tx.Create(&preset).Error; err != nil {
				return nil, fmt.Errorf("create preset for %s in %s: %w", row.PluginID, row.ProfileID, err)
			}
			binding := presetBinding{ProfileID: row.ProfileID, PluginID: row.PluginID, Enabled: true}
			if err := tx.Find(&binding).Error; err != nil {
				return nil, fmt.Errorf("read profile binding: %w", err)
			}
			binding.PresetID = preset.ID
			if err := tx.Save(&binding).Error; err != nil {
				return nil, fmt.Errorf("bind preset for %s in %s: %w", row.PluginID, row.ProfileID, err)
			}
		}
		value := presetOverride{PluginID: row.PluginID, PresetID: row.ProfileID, Path: row.Path, Value: row.Value}
		if err := tx.Create(&value).Error; err != nil {
			return nil, fmt.Errorf("migrate preset field %s for %s in %s: %w", row.Path, row.PluginID, row.ProfileID, err)
		}
	}

	// 3. 全部覆盖和引用写入后再移除旧表。
	if err := tx.Exec(pluginPresetsFinish).Error; err != nil {
		return nil, fmt.Errorf("remove previous profile overrides: %w", err)
	}
	return nil, nil
}
