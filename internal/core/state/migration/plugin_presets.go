package migration

import (
	"fmt"
	"log/slog"

	"gorm.io/gorm"
)

// migratePluginPresets 将旧版按顶层配置文件直挂的 profile_override 迁移为组件级独立的 plugin_preset 与 plugin_preset_override。
func migratePluginPresets(tx *gorm.DB) ([]slog.Attr, error) {
	// 1. 读取旧 profile 名称映射，用于为迁移出的方案保留可读名称。
	var profileRows []struct {
		ID   string `gorm:"column:id"`
		Name string `gorm:"column:name"`
	}
	if err := tx.Table("profile").Select("id, name").Find(&profileRows).Error; err != nil {
		return nil, err
	}
	profileNames := make(map[string]string, len(profileRows))
	for _, row := range profileRows {
		profileNames[row.ID] = row.Name
	}

	// 2. 收集存在非空覆盖的 (plugin_id, profile_id) 组合，保持稳定顺序。
	var groups []struct {
		PluginID  string `gorm:"column:plugin_id"`
		ProfileID string `gorm:"column:profile_id"`
	}
	if err := tx.Table("profile_override").
		Select("DISTINCT plugin_id, profile_id").
		Where("profile_id <> ?", "default").
		Order("plugin_id ASC, profile_id ASC").
		Find(&groups).Error; err != nil {
		return nil, err
	}

	// 3. 为每个非空组创建组件级配置方案，搬移覆盖行并回填 profile_plugin.preset_id。
	nextSeq := make(map[string]int64)
	usedNames := make(map[string]map[string]bool)
	for _, group := range groups {
		if usedNames[group.PluginID] == nil {
			usedNames[group.PluginID] = make(map[string]bool)
		}
		baseName := profileNames[group.ProfileID]
		if baseName == "" {
			baseName = group.ProfileID
		}
		name := baseName
		for suffix := 2; usedNames[group.PluginID][name]; suffix++ {
			name = fmt.Sprintf("%s (%d)", baseName, suffix)
		}
		usedNames[group.PluginID][name] = true
		nextSeq[group.PluginID]++

		if err := tx.Exec(
			`INSERT INTO plugin_preset (plugin_id, id, name, preset_seq) VALUES (?, ?, ?, ?)`,
			group.PluginID, group.ProfileID, name, nextSeq[group.PluginID],
		).Error; err != nil {
			return nil, err
		}
		if err := tx.Exec(
			`INSERT INTO plugin_preset_override (plugin_id, preset_id, path, value)
			 SELECT plugin_id, profile_id, path, value FROM profile_override WHERE plugin_id = ? AND profile_id = ?`,
			group.PluginID, group.ProfileID,
		).Error; err != nil {
			return nil, err
		}
		if err := tx.Exec(
			`INSERT INTO profile_plugin (profile_id, plugin_id, enabled, preset_id) VALUES (?, ?, 1, ?)
			 ON CONFLICT(profile_id, plugin_id) DO UPDATE SET preset_id = excluded.preset_id`,
			group.ProfileID, group.PluginID, group.ProfileID,
		).Error; err != nil {
			return nil, err
		}
	}

	// 4. 清理旧表，统一由 plugin_preset_override 持久化覆盖值。
	if err := tx.Exec(`DROP TABLE profile_override`).Error; err != nil {
		return nil, err
	}
	return nil, nil
}
