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

// AdapterObservation 记录一条事件要写入数据库的会话和菜单变化。
type AdapterObservation struct {
	Chat       *Chat            // nil 表示当前事件不更新会话目录。
	Menu       *CommandMenuChat // nil 表示当前事件不更新菜单关系。
	Membership *bool            // 与 Menu 一起保存；nil 保留原 Bot 成员身份。
}

// PutAdapterCursor 保存这个实例的接收位置，不需要传入事件。
// cursor 为 nil 或空切片时，都清空旧游标。要保留旧游标，请在 RecordAdapterUpdate 中传 nil。
func (s *Store) PutAdapterCursor(ctx context.Context, pluginID, instanceID string, cursor []byte) error {
	if cursor == nil {
		cursor = []byte{}
	}
	return s.RecordAdapterUpdate(ctx, pluginID, instanceID, cursor, nil)
}

// RecordAdapterUpdate 在一次事务里保存实例的游标和这批事件带来的会话、菜单变更。
// cursor 为 nil 就保留旧值，非 nil 但为空就清空。
// 有一条记录保存失败时，撤销整批写入。错误里的事件下标从 0 开始。
// 这里只写数据库，事件由调用方在提交成功后入队。
func (s *Store) RecordAdapterUpdate(ctx context.Context, pluginID, instanceID string, cursor []byte, observations []AdapterObservation) error {
	now := time.Now().UTC()
	return database.Transaction(ctx, s.db, func(tx *gorm.DB) error {
		// 1. 把传入的游标写到同一事务里。它不能在会话状态之前单独提交。
		if cursor != nil {
			if err := tx.Clauses(clause.OnConflict{UpdateAll: true}).Create(&adapterCursor{InstanceID: instanceID, PluginID: pluginID, Cursor: cursor, UpdatedAt: now.UnixMilli()}).Error; err != nil {
				return err
			}
		}

		// 2. 按输入顺序应用事件的会话和菜单变化，保留同一会话的状态变化顺序。
		// 任一条失败时附上事件下标，事务同时撤销前面的变化和游标写入。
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
