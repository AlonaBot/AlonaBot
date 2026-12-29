package profile

import (
	"context"

	"github.com/AlonaBot/AlonaBot/internal/core/state/database"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const columnOperation = "operation"

// Tool 保存工具或确认操作的策略覆盖。
type Tool struct {
	ProfileID string `gorm:"column:profile_id;primaryKey"`
	PluginID  string `gorm:"column:plugin_id;primaryKey"`
	Name      string `gorm:"column:name;primaryKey"`
	Operation bool   `gorm:"column:operation;primaryKey"`
	Policy    string `gorm:"column:policy"` // allow、confirm 或 deny；继承时没有记录。
}

// TableName 指定工具策略覆盖表。
func (Tool) TableName() string { return "profile_tool" }

// PutTools 在同一事务中更新所列策略；inherit 删除该项。
func (s *Store) PutTools(ctx context.Context, rows []Tool) error {
	return database.Transaction(ctx, s.db, func(tx *gorm.DB) error {
		for _, row := range rows {
			if row.Policy == "inherit" {
				key := &Tool{ProfileID: row.ProfileID, PluginID: row.PluginID, Name: row.Name}
				if err := tx.Where(key).Where(clause.Eq{Column: columnOperation, Value: row.Operation}).Delete(&Tool{}).Error; err != nil {
					return err
				}
			} else if err := tx.Clauses(clause.OnConflict{UpdateAll: true}).Create(&row).Error; err != nil {
				return err
			}
		}
		return nil
	})
}
