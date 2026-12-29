package profile

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/AlonaBot/AlonaBot/internal/core/state/database"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const columnPresetSequence = "preset_seq"

// Plugin 保存配置文件内的插件开关与绑定的组件配置方案；缺行表示启用且使用默认方案。
type Plugin struct {
	ProfileID string `gorm:"column:profile_id;primaryKey"`
	PluginID  string `gorm:"column:plugin_id;primaryKey"`
	Enabled   bool   `gorm:"column:enabled"`
	PresetID  string `gorm:"column:preset_id;default:''"`
}

// TableName 指定配置文件插件装配表。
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

// PatchPlugin 在同一事务内创建必要的方案、保存开关和绑定、更新覆盖并校验下发预算。
func (s *Store) PatchPlugin(ctx context.Context, row Plugin, create *Preset, values map[string]json.RawMessage, validate OverrideValidator) error {
	return database.Transaction(ctx, s.db, func(tx *gorm.DB) error {
		if create != nil {
			if err := insertPreset(tx, *create); err != nil {
				return err
			}
		} else if row.PresetID != "" {
			var preset Preset
			if err := tx.Where(&Preset{PluginID: row.PluginID, ID: row.PresetID}).Take(&preset).Error; err != nil {
				return err
			}
		}
		if err := tx.Clauses(clause.OnConflict{UpdateAll: true}).Create(&row).Error; err != nil {
			return err
		}
		if err := applyPresetOverrides(tx, row.PluginID, row.PresetID, values); err != nil {
			return err
		}
		return ValidateOverrides(tx, row.PluginID, validate)
	})
}

// insertPreset 在写事务内按组件分配方案序号。
func insertPreset(tx *gorm.DB, row Preset) error {
	var last Preset
	if err := tx.Where(&Preset{PluginID: row.PluginID}).Order(clause.OrderByColumn{Column: clause.Column{Name: columnPresetSequence}, Desc: true}).Limit(1).Find(&last).Error; err != nil {
		return err
	}
	row.Sequence = last.Sequence + 1
	return tx.Create(&row).Error
}

// CreatePreset 创建组件级配置方案，可选从同一组件的已有方案复制覆盖值，并校验插件覆盖总预算。
func (s *Store) CreatePreset(ctx context.Context, row Preset, copyFrom string, initial map[string]json.RawMessage, validate OverrideValidator) error {
	return database.Transaction(ctx, s.db, func(tx *gorm.DB) error {
		// 1. 为新方案分配组件内递增顺序并写入方案记录。
		if err := insertPreset(tx, row); err != nil {
			return err
		}

		// 2. 先复制来源方案的原始覆盖，再叠加初始覆盖值。
		if copyFrom != "" {
			var values []PresetOverride
			if err := tx.Where(&PresetOverride{PluginID: row.PluginID, PresetID: copyFrom}).Find(&values).Error; err != nil {
				return err
			}
			for _, value := range values {
				value.PresetID = row.ID
				if err := tx.Create(&value).Error; err != nil {
					return err
				}
			}
		}
		if err := applyPresetOverrides(tx, row.PluginID, row.ID, initial); err != nil {
			return err
		}

		// 3. 校验该插件更新后的方案覆盖全集。
		return ValidateOverrides(tx, row.PluginID, validate)
	})
}

// UpdatePreset 在单事务内重命名配置方案并局部更新其覆盖值，校验插件覆盖总预算。
func (s *Store) UpdatePreset(ctx context.Context, pluginID, presetID string, name *string, values map[string]json.RawMessage, validate OverrideValidator) error {
	return database.Transaction(ctx, s.db, func(tx *gorm.DB) error {
		var row Preset
		if err := tx.Where(&Preset{PluginID: pluginID, ID: presetID}).Take(&row).Error; err != nil {
			return err
		}
		if name != nil {
			row.Name = *name
			if err := tx.Save(&row).Error; err != nil {
				return err
			}
		}
		if err := applyPresetOverrides(tx, pluginID, presetID, values); err != nil {
			return err
		}
		return ValidateOverrides(tx, pluginID, validate)
	})
}

// DeletePreset 删除指定配置方案，并在同一事务内将所有引用它的配置文件回退至默认方案。
func (s *Store) DeletePreset(ctx context.Context, pluginID, presetID string) error {
	return database.Transaction(ctx, s.db, func(tx *gorm.DB) error {
		var bindings []Plugin
		if err := tx.Where(&Plugin{PluginID: pluginID, PresetID: presetID}).Find(&bindings).Error; err != nil {
			return err
		}
		for _, binding := range bindings {
			binding.PresetID = ""
			if err := tx.Save(&binding).Error; err != nil {
				return err
			}
		}
		return tx.Delete(&Preset{PluginID: pluginID, ID: presetID}).Error
	})
}

// applyPresetOverrides 将一组字段覆盖写入方案表，JSON null 删除对应路径。
func applyPresetOverrides(tx *gorm.DB, pluginID, presetID string, values map[string]json.RawMessage) error {
	for path, value := range values {
		row := PresetOverride{PluginID: pluginID, PresetID: presetID, Path: path, Value: string(value)}
		if string(value) == "null" {
			if err := tx.Delete(&row).Error; err != nil {
				return err
			}
		} else if err := tx.Clauses(clause.OnConflict{UpdateAll: true}).Create(&row).Error; err != nil {
			return err
		}
	}
	return nil
}

// PurgeObjects 列出 --purge 将由安装外键级联清除的配置文件与方案记录。
func (s *Store) PurgeObjects(ctx context.Context, pluginID string) ([]string, error) {
	var result []string
	for _, model := range []interface{ TableName() string }{
		Preset{PluginID: pluginID}, PresetOverride{PluginID: pluginID}, Plugin{PluginID: pluginID}, Tool{PluginID: pluginID},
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
