package component

import (
	"context"
	"slices"
	"strings"
	"time"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/state/database"
	"gorm.io/gorm"
)

type pluginOperation struct {
	PluginID      string        `gorm:"column:plugin_id;primaryKey"`
	Name          string        `gorm:"column:name;primaryKey"`
	Description   string        `gorm:"column:description"`
	DefaultPolicy pb.ToolPolicy `gorm:"column:default_policy"`
	Effect        pb.ToolEffect `gorm:"column:effect"`
	UpdatedAt     string        `gorm:"column:updated_at;autoUpdateTime:false"` // 目录同步时间，UTC RFC3339Nano 文本。
}

// TableName 返回动态操作目录使用的表名。
func (pluginOperation) TableName() string { return "plugin_operation" }

// ReplaceOperations 在事务内替换插件的完整动态操作目录；空列表清除声明。
func (s *Store) ReplaceOperations(ctx context.Context, pluginID string, specs []*pb.ToolOperationSpec) error {
	if pluginID == "" {
		return database.ErrEmptyPluginID
	}

	// 1. 将已校验的协议声明转换为同一更新时间的持久记录。
	now := time.Now().UTC().Format(time.RFC3339Nano)
	rows := make([]pluginOperation, 0, len(specs))
	for _, spec := range specs {
		rows = append(rows, pluginOperation{PluginID: pluginID, Name: spec.GetName(), Description: spec.GetDescription(), DefaultPolicy: spec.GetDefaultPolicy(), Effect: spec.GetEffect(), UpdatedAt: now})
	}

	// 2. 删除和写入共用事务，失败时保留上一份完整目录。
	return database.Transaction(ctx, s.db, func(tx *gorm.DB) error {
		if err := tx.Where(&pluginOperation{PluginID: pluginID}).Delete(&pluginOperation{}).Error; err != nil {
			return err
		}
		if len(rows) == 0 {
			return nil
		}
		return tx.Create(&rows).Error
	})
}

// ListOperations 按操作名返回插件已持久化的动态声明。
func (s *Store) ListOperations(ctx context.Context, pluginID string) ([]*pb.ToolOperationSpec, error) {
	if pluginID == "" {
		return nil, database.ErrEmptyPluginID
	}
	var rows []pluginOperation
	if err := s.db.WithContext(ctx).Where(&pluginOperation{PluginID: pluginID}).Find(&rows).Error; err != nil {
		return nil, err
	}
	slices.SortFunc(rows, func(a, b pluginOperation) int { return strings.Compare(a.Name, b.Name) })
	result := make([]*pb.ToolOperationSpec, 0, len(rows))
	for _, row := range rows {
		result = append(result, &pb.ToolOperationSpec{Name: row.Name, Description: row.Description, DefaultPolicy: row.DefaultPolicy, Effect: row.Effect})
	}
	return result, nil
}

// DeleteOperations 清除插件的动态操作目录。
func (s *Store) DeleteOperations(ctx context.Context, pluginID string) error {
	return s.ReplaceOperations(ctx, pluginID, nil)
}
