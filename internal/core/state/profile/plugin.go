package profile

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/AlonaBot/AlonaBot/internal/core/state/database"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Plugin 保存配置文件内的插件开关；缺行表示启用。
type Plugin struct {
	ProfileID string `gorm:"column:profile_id;primaryKey"`
	PluginID  string `gorm:"column:plugin_id;primaryKey"`
	Enabled   bool   `gorm:"column:enabled"`
}

// TableName 指定插件开关表。
func (Plugin) TableName() string { return "profile_plugin" }

// SessionPluginEnabled 在同一快照中读取目标会话的配置文件和插件开关，未单独设置时启用。
func (s *Store) SessionPluginEnabled(ctx context.Context, instance, session, defaultID, pluginID string) (bool, error) {
	var enabled bool
	err := database.Transaction(ctx, s.db, func(tx *gorm.DB) error {
		id, err := sessionProfileID(tx, instance, session, defaultID)
		if err != nil {
			return err
		}
		var row Plugin
		result := tx.Where(&Plugin{ProfileID: id, PluginID: pluginID}).Find(&row)
		if result.Error != nil {
			return result.Error
		}
		enabled = result.RowsAffected == 0 || row.Enabled
		return nil
	}, &sql.TxOptions{ReadOnly: true})
	return enabled, err
}

// PatchPlugin 原子更新开关与覆盖；validate 校验更新后的插件覆盖全集，nil 跳过集合校验。
func (s *Store) PatchPlugin(ctx context.Context, profileID, pluginID string, enabled *bool, values map[string]json.RawMessage, validate OverrideValidator) error {
	return database.Transaction(ctx, s.db, func(tx *gorm.DB) error {
		// 1. 写入开关与覆盖，null 删除指定的覆盖。
		if enabled != nil {
			row := Plugin{ProfileID: profileID, PluginID: pluginID, Enabled: *enabled}
			if err := tx.Clauses(clause.OnConflict{UpdateAll: true}).Create(&row).Error; err != nil {
				return err
			}
		}
		for path, value := range values {
			row := Override{ProfileID: profileID, PluginID: pluginID, Path: path, Value: string(value)}
			if string(value) == "null" {
				if err := tx.Delete(&row).Error; err != nil {
					return err
				}
			} else if err := tx.Clauses(clause.OnConflict{UpdateAll: true}).Create(&row).Error; err != nil {
				return err
			}
		}

		// 2. 用同一事务的候选行校验插件的覆盖全集。
		return ValidateOverrides(tx, pluginID, validate)
	})
}

// PurgeObjects 列出 --purge 将由安装外键级联清除的配置文件记录。
func (s *Store) PurgeObjects(ctx context.Context, pluginID string) ([]string, error) {
	var result []string
	for _, model := range []interface{ TableName() string }{
		Override{PluginID: pluginID}, Plugin{PluginID: pluginID}, Tool{PluginID: pluginID},
	} {
		var count int64
		if err := s.db.WithContext(ctx).Model(model).Where(model).Count(&count).Error; err != nil {
			return nil, err
		}
		if count > 0 {
			result = append(result, model.TableName())
		}
	}
	return result, nil
}
