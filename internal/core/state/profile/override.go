package profile

import (
	"encoding/json"
	"reflect"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const columnProfileID = "profile_id"

// Override 保留插件字段覆盖的原始 JSON，包括已失效的项。
type Override struct {
	ProfileID string `gorm:"column:profile_id;primaryKey"`
	PluginID  string `gorm:"column:plugin_id;primaryKey"`
	Path      string `gorm:"column:path;primaryKey"`
	Value     string `gorm:"column:value"`
}

// TableName 指定字段覆盖表。
func (Override) TableName() string { return "profile_override" }

// OverrideValidator 校验事务中的候选覆盖，只读取传入的行与调用方已绑定的 Schema。
type OverrideValidator func([]Override) error

// ValidateOverrides 将当前事务的候选覆盖交给纯校验回调；pluginID 为空时读取所有插件。
func ValidateOverrides(tx *gorm.DB, pluginID string, validate OverrideValidator) error {
	if validate == nil {
		return nil
	}

	var rows []Override
	if err := tx.Where(&Override{PluginID: pluginID}).Find(&rows).Error; err != nil {
		return err
	}
	return validate(rows)
}

// RewriteOverrides 改写匹配旧值的配置文件字段覆盖，按 Profile ID 返回受影响记录。
func RewriteOverrides(tx *gorm.DB, pluginID, path string, oldValue any, newJSON string, remove bool) ([]string, error) {
	var updated []string
	var overrides []Override
	if err := tx.Where(&Override{PluginID: pluginID, Path: path}).Order(clause.OrderByColumn{Column: clause.Column{Name: columnProfileID}}).Find(&overrides).Error; err != nil {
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
		updated = append(updated, row.ProfileID)
	}
	return updated, nil
}
