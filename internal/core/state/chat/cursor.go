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
	UpdatedAt  int64  `gorm:"column:updated_at;autoUpdateTime:false"` // 毫秒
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

// AdapterObservation 保存单条入站事件的会话目录、菜单及 Bot 成员身份变化。
type AdapterObservation struct {
	Chat       *Chat
	Menu       *CommandMenuChat
	Membership *bool // nil 表示没有成员变化。
}

// PutAdapterCursor 显式保存游标，即使它为空。
func (s *Store) PutAdapterCursor(ctx context.Context, pluginID, instanceID string, cursor []byte) error {
	if cursor == nil {
		cursor = []byte{}
	}
	return s.RecordAdapterUpdate(ctx, pluginID, instanceID, cursor, nil)
}

// RecordAdapterUpdate 在同一事务中按顺序处理观察结果和游标。nil 游标保持原值。
func (s *Store) RecordAdapterUpdate(ctx context.Context, pluginID, instanceID string, cursor []byte, observations []AdapterObservation) error {
	now := time.Now().UTC()
	return database.Transaction(ctx, s.db, func(tx *gorm.DB) error {
		if cursor != nil {
			if err := tx.Clauses(clause.OnConflict{UpdateAll: true}).Create(&adapterCursor{InstanceID: instanceID, PluginID: pluginID, Cursor: cursor, UpdatedAt: now.UnixMilli()}).Error; err != nil {
				return err
			}
		}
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
