package chat

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/AlonaBot/AlonaBot/internal/core/state/database"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type adapterCursor struct {
	InstanceID string `gorm:"column:instance_id;primaryKey"`
	PluginID   string `gorm:"column:plugin_id"`
	Cursor     []byte `gorm:"column:cursor"`
	UpdatedAt  int64  `gorm:"column:updated_at;autoUpdateTime:false"` // 自 Unix 纪元起的毫秒数。
}

// TableName 返回 Adapter 实例游标使用的表名。
func (adapterCursor) TableName() string { return "adapter_cursor" }

// AdapterCursor 读取实例的已持久化游标；没有记录时返回 nil, nil。
func (s *Store) AdapterCursor(ctx context.Context, instanceID string) ([]byte, error) {
	var row adapterCursor
	err := s.db.WithContext(ctx).Where(clause.Eq{Column: clause.PrimaryColumn, Value: instanceID}).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return row.Cursor, err
}

// AdapterObservation 保存一条已验证事件产生的待提交会话、菜单与 Bot 成员变更。
type AdapterObservation struct {
	Chat       *Chat            // nil 表示当前事件不更新会话目录。
	Menu       *CommandMenuChat // nil 表示当前事件不更新菜单关系。
	Membership *bool            // 与 Menu 一起保存；nil 保留原 Bot 成员身份。
}

// PutAdapterCursor 为 instanceID 显式保存 pluginID 的接收游标，不记录新事件。
// nil 与空切片都清空已有游标；保留原值的调用应通过 RecordAdapterUpdate 省略游标。
func (s *Store) PutAdapterCursor(ctx context.Context, pluginID, instanceID string, cursor []byte) error {
	if cursor == nil {
		cursor = []byte{}
	}
	return s.RecordAdapterUpdate(ctx, pluginID, instanceID, cursor, nil)
}

// RecordAdapterUpdate 在同一事务内按输入顺序为 instanceID 写入 observations 与可选游标。
// cursor 为 nil 时保留原值，非 nil 空切片清空。任何写入失败会回滚整个事务；
// 观察失败附带从零开始的事件下标。此方法不投递事件，调用方只在提交成功后入队。
func (s *Store) RecordAdapterUpdate(ctx context.Context, pluginID, instanceID string, cursor []byte, observations []AdapterObservation) error {
	now := time.Now().UTC()
	return database.Transaction(ctx, s.db, func(tx *gorm.DB) error {
		// 1. 只在提供游标时写入新值，写入随当前事务一起提交或回滚。
		if cursor != nil {
			if err := tx.Clauses(clause.OnConflict{UpdateAll: true}).Create(&adapterCursor{InstanceID: instanceID, PluginID: pluginID, Cursor: cursor, UpdatedAt: now.UnixMilli()}).Error; err != nil {
				return err
			}
		}

		// 2. 按平台顺序保存会话、菜单和成员观察；失败保留事件下标并撤销整批写入。
		for index, observation := range observations {
			if observation.Chat != nil {
				if err := putChat(tx, observation.Chat, now); err != nil {
					return fmt.Errorf("event %d: %w", index, err)
				}
			}
			if observation.Menu != nil {
				if err := observeMenuChat(tx, *observation.Menu, observation.Membership); err != nil {
					return fmt.Errorf("event %d: %w", index, err)
				}
			}
		}
		return nil
	})
}

// DeleteCursor 在实例清理事务内移除该实例的游标。
func DeleteCursor(tx *gorm.DB, instance string) error {
	return tx.Delete(&adapterCursor{InstanceID: instance}).Error
}

// PurgePluginCursors 清除卸载组件的游标；预览时只列出存在匹配记录的表。
func PurgePluginCursors(db *gorm.DB, pluginID string, preview bool) ([]string, error) {
	model := &adapterCursor{}
	query := db.Where(clause.Eq{Column: database.ColumnPluginID, Value: pluginID})
	if !preview {
		return nil, query.Delete(model).Error
	}
	var count int64
	if err := query.Model(model).Count(&count).Error; err != nil || count == 0 {
		return nil, err
	}
	return []string{model.TableName()}, nil
}
