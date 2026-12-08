package policy

import (
	"github.com/AlonaBot/AlonaBot/internal/core/state/database"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// PurgePlugin 清除卸载插件的命令和工具策略；预览时只列出存在匹配记录的表。
func PurgePlugin(db *gorm.DB, pluginID string, preview bool) ([]string, error) {
	owned := clause.Eq{Column: database.ColumnPluginID, Value: pluginID}
	var names []string
	for _, model := range []interface{ TableName() string }{&Command{}, &Tool{}} {
		if !preview {
			if err := db.Where(owned).Delete(model).Error; err != nil {
				return nil, err
			}
			continue
		}
		var count int64
		if err := db.Model(model).Where(owned).Count(&count).Error; err != nil {
			return nil, err
		}
		if count > 0 {
			names = append(names, model.TableName())
		}
	}
	return names, nil
}
