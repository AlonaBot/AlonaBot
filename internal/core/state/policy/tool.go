package policy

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

// Tool 保存按插件与服务名指定的工具策略覆盖。
type Tool struct {
	PluginID string        `gorm:"column:plugin_id;primaryKey"`
	Service  string        `gorm:"column:service_name;primaryKey"`
	Policy   pb.ToolPolicy `gorm:"column:policy"`
}

// TableName 指定工具策略表。
func (Tool) TableName() string { return "tool_policy" }

// SetTool 在安装记录核对后改写工具策略，UNSPECIFIED 删除覆盖。
func SetTool(tx *gorm.DB, row Tool) error {
	if row.Policy == pb.ToolPolicy_TOOL_POLICY_UNSPECIFIED {
		return tx.Where(toolKey(row.PluginID, row.Service)).Delete(&Tool{}).Error
	}
	return tx.Clauses(clause.OnConflict{UpdateAll: true}).Create(&row).Error
}

// GetTool 读取工具覆盖；未保存覆盖时返回 database.ErrNotFound。
func (s *Store) GetTool(ctx context.Context, pluginID, service string) (pb.ToolPolicy, error) {
	var row Tool
	err := s.db.WithContext(ctx).Where(toolKey(pluginID, service)).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return row.Policy, fmt.Errorf("tool %s/%s: %w", pluginID, service, database.ErrNotFound)
	}
	return row.Policy, err
}

// Tools 读取全部保存的覆盖；排序由工具目录完成。
func (s *Store) Tools(ctx context.Context) ([]Tool, error) {
	var rows []Tool
	err := s.db.WithContext(ctx).Find(&rows).Error
	return rows, err
}

// toolKey 用精确等值条件匹配组件 ID 与工具服务名称。
func toolKey(pluginID, service string) clause.Expression {
	return clause.And(clause.Eq{Column: database.ColumnPluginID, Value: pluginID}, clause.Eq{Column: columnServiceName, Value: service})
}
