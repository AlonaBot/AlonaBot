package state

import (
	"context"
	"errors"
	"fmt"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/state/database"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const columnServiceName = "service_name"

// ToolPolicy 保存按插件与服务名指定的工具策略覆盖。
type ToolPolicy struct {
	PluginID string        `gorm:"column:plugin_id;primaryKey"`
	Service  string        `gorm:"column:service_name;primaryKey"`
	Policy   pb.ToolPolicy `gorm:"column:policy"`
}

// TableName 指定工具策略表。
func (ToolPolicy) TableName() string { return "tool_policy" }

// SetToolPolicy 在同一事务内核对全部安装记录并保存覆盖；UNSPECIFIED 删除覆盖。
// 调用方负责策略取值校验；安装记录缺失时返回 database.ErrNotFound。
func (s *Store) SetToolPolicy(ctx context.Context, rows ...ToolPolicy) error {
	return database.Transaction(ctx, s.db, func(tx *gorm.DB) error {
		for index, row := range rows {
			// 删除也要求存在安装记录；后续任一项失败时回滚先前写入。
			var installed installation
			err := tx.Where(clause.Eq{Column: clause.PrimaryColumn, Value: row.PluginID}).Take(&installed).Error
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return fmt.Errorf("items[%d] plugin %s: %w", index, row.PluginID, database.ErrNotFound)
			}
			if err != nil {
				return fmt.Errorf("items[%d]: %w", index, err)
			}
			if row.Policy == pb.ToolPolicy_TOOL_POLICY_UNSPECIFIED {
				err = tx.Where(toolPolicyKey(row.PluginID, row.Service)).Delete(&ToolPolicy{}).Error
			} else {
				err = tx.Clauses(clause.OnConflict{UpdateAll: true}).Create(&row).Error
			}
			if err != nil {
				return fmt.Errorf("items[%d]: %w", index, err)
			}
		}
		return nil
	})
}

// GetToolPolicy 读取工具覆盖；未保存覆盖时返回 database.ErrNotFound。
func (s *Store) GetToolPolicy(ctx context.Context, pluginID, service string) (pb.ToolPolicy, error) {
	var row ToolPolicy
	err := s.db.WithContext(ctx).Where(toolPolicyKey(pluginID, service)).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return row.Policy, fmt.Errorf("tool %s/%s: %w", pluginID, service, database.ErrNotFound)
	}
	return row.Policy, err
}

// ToolPolicies 读取全部保存的覆盖；排序由工具目录完成。
func (s *Store) ToolPolicies(ctx context.Context) ([]ToolPolicy, error) {
	var rows []ToolPolicy
	err := s.db.WithContext(ctx).Find(&rows).Error
	return rows, err
}

// toolPolicyKey 用精确等值条件匹配组件 ID 与工具服务名称。
func toolPolicyKey(pluginID, service string) clause.Expression {
	return clause.And(clause.Eq{Column: database.ColumnPluginID, Value: pluginID}, clause.Eq{Column: columnServiceName, Value: service})
}
