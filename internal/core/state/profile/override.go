package profile

import (
	"encoding/json"
	"reflect"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const columnPresetID = "preset_id"

// Preset 保存组件级独立配置方案的身份与创建顺序。
type Preset struct {
	PluginID string `gorm:"column:plugin_id;primaryKey"`
	ID       string `gorm:"column:id;primaryKey"`
	Name     string `gorm:"column:name"`
	Sequence int64  `gorm:"column:preset_seq"`
}

// TableName 指定组件配置方案表。
func (Preset) TableName() string { return "plugin_preset" }

// PresetOverride 保留组件配置方案字段覆盖的原始 JSON，包括已失效的项。
type PresetOverride struct {
	PluginID string `gorm:"column:plugin_id;primaryKey"`
	PresetID string `gorm:"column:preset_id;primaryKey"`
	Path     string `gorm:"column:path;primaryKey"`
	Value    string `gorm:"column:value"`
}

// TableName 指定组件配置方案覆盖表。
func (PresetOverride) TableName() string { return "plugin_preset_override" }

// OverrideValidator 校验事务中的候选方案覆盖，只读取传入的行与调用方已绑定的 Schema。
type OverrideValidator func([]PresetOverride, []Plugin) error

// ValidateOverrides 将当前事务的候选方案覆盖交给纯校验回调；pluginID 为空时读取所有插件。
func ValidateOverrides(tx *gorm.DB, pluginID string, validate OverrideValidator) error {
	if validate == nil {
		return nil
	}

	var rows []PresetOverride
	if err := tx.Where(&PresetOverride{PluginID: pluginID}).Find(&rows).Error; err != nil {
		return err
	}
	var bindings []Plugin
	if err := tx.Where(&Plugin{PluginID: pluginID}).Find(&bindings).Error; err != nil {
		return err
	}
	return validate(rows, bindings)
}

// RewriteOverrides 改写匹配旧值的配置方案字段覆盖，按 Preset ID 返回受影响记录。
func RewriteOverrides(tx *gorm.DB, pluginID, path string, oldValue any, newJSON string, remove bool) ([]string, error) {
	var updated []string
	var overrides []PresetOverride
	if err := tx.Where(&PresetOverride{PluginID: pluginID, Path: path}).Order(clause.OrderByColumn{Column: clause.Column{Name: columnPresetID}}).Find(&overrides).Error; err != nil {
		return nil, err
	}
	for _, row := range overrides {
		var stored any
		decoder := json.NewDecoder(strings.NewReader(row.Value))
		decoder.UseNumber()
		if err := decoder.Decode(&stored); err != nil {
			return nil, err
		}
		if !reflect.DeepEqual(stored, oldValue) {
			continue
		}
		if remove {
			if err := tx.Delete(&row).Error; err != nil {
				return nil, err
			}
		} else {
			row.Value = newJSON
			if err := tx.Save(&row).Error; err != nil {
				return nil, err
			}
		}
		updated = append(updated, row.PresetID)
	}
	return updated, nil
}
