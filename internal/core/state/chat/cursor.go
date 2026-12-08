package chat

import (
	"context"
	"errors"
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

// PutAdapterCursor 在同一事务中持久化游标、聊天与账号菜单关系；nil 项保持原记录。
// 空名称与未知类型保留已有值，首次活跃时刻在聊天更新时保持不变。
func (s *Store) PutAdapterCursor(ctx context.Context, pluginID, instanceID string, cursor []byte, chat *Chat, menu *CommandMenuChat, membership *bool) error {
	// 空游标对无重放能力的平台有效，以空 BLOB 保存，满足 NOT NULL 契约。
	if cursor == nil {
		cursor = []byte{}
	}
	return s.recordAdapterEvent(ctx, pluginID, instanceID, cursor, chat, menu, membership, true)
}

// ObserveAdapterEvent 保存管理注入的聊天与菜单关系，保留真实 Adapter 接收游标。
func (s *Store) ObserveAdapterEvent(ctx context.Context, pluginID, instanceID string, chat *Chat, menu *CommandMenuChat, membership *bool) error {
	return s.recordAdapterEvent(ctx, pluginID, instanceID, nil, chat, menu, membership, false)
}

// recordAdapterEvent 在同一事务内保存需要更新的 Adapter 游标、会话、菜单和成员状态。
func (s *Store) recordAdapterEvent(ctx context.Context, pluginID, instanceID string, cursor []byte, chat *Chat, menu *CommandMenuChat, membership *bool, saveCursor bool) error {
	now := time.Now().UTC()
	return database.Transaction(ctx, s.db, func(tx *gorm.DB) error {
		if saveCursor {
			if err := tx.Clauses(clause.OnConflict{UpdateAll: true}).Create(&adapterCursor{InstanceID: instanceID, PluginID: pluginID, Cursor: cursor, UpdatedAt: now.UnixMilli()}).Error; err != nil {
				return err
			}
		}
		if chat != nil {
			if err := putChat(tx, chat, now); err != nil {
				return err
			}
		}
		if menu != nil {
			return observeMenuChat(tx, *menu, membership)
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
