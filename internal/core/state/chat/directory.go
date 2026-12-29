package chat

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	columnAdapterID  = "adapter_id"
	columnInstanceID = "instance_id"
	columnChatID     = "chat_id"
	columnLastSeen   = "last_seen"
)

// Chat 保存 Core 见过的聊天；同一聊天的所有话题共用一条记录。
type Chat struct {
	AdapterID, ChatID   string
	ChatType            string // private、group、channel；空串表示未知。
	Title, InstanceID   string
	FirstSeen, LastSeen time.Time // Core 接纳事件的时刻，精确到毫秒。
}

// Key 指定实例内唯一的类型化聊天，省略话题。
type Key struct{ InstanceID, ChatID string }

// Query 指定搜索、筛选或精确聊天键，以及返回条数。
type Query struct {
	Search, ChatType, AdapterID string
	Keys                        []Key // 非 nil 时只按键取回，忽略搜索与筛选。
	Limit                       int   // 正数限制条数；0 返回全部匹配记录。
}

type chatRecord struct {
	InstanceID                 string `gorm:"primaryKey"`
	ChatID                     string `gorm:"primaryKey"`
	ChatType, Title, AdapterID string
	FirstSeen, LastSeen        int64
}

// TableName 返回会话目录迁移定义的表名。
func (chatRecord) TableName() string { return "chat" }

// Get 按实例与会话 ID 读取目录；未见过的会话返回 found=false。
func (s *Store) Get(ctx context.Context, key Key) (chat Chat, found bool, err error) {
	var row chatRecord
	err = s.db.WithContext(ctx).Where(&chatRecord{InstanceID: key.InstanceID, ChatID: key.ChatID}).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return Chat{}, false, nil
	}
	if err != nil {
		return Chat{}, false, err
	}
	return Chat{AdapterID: row.AdapterID, ChatID: row.ChatID, ChatType: row.ChatType, Title: row.Title, InstanceID: row.InstanceID,
		FirstSeen: time.UnixMilli(row.FirstSeen).UTC(), LastSeen: time.UnixMilli(row.LastSeen).UTC()}, true, nil
}

// putChat 新增或刷新会话记录，保留首次看到的时间以及本次未提供的名称和类型。
func putChat(tx *gorm.DB, chat *Chat, now time.Time) error {
	columns := []string{columnLastSeen}
	if chat.Title != "" {
		columns = append(columns, "title")
	}
	if chat.ChatType != "" {
		columns = append(columns, "chat_type")
	}
	return tx.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: columnInstanceID}, {Name: columnChatID}},
		DoUpdates: clause.AssignmentColumns(columns),
	}).Create(&chatRecord{AdapterID: chat.AdapterID, ChatID: chat.ChatID, ChatType: chat.ChatType, Title: chat.Title, InstanceID: chat.InstanceID, FirstSeen: now.UnixMilli(), LastSeen: now.UnixMilli()}).Error
}

// List 按最近活跃时刻从新到旧返回聊天；more 表示匹配数超出 Limit。
// 搜索按 Unicode 小写匹配名称与 chat_id，保留搜索词中的通配符原文。
func (s *Store) List(ctx context.Context, q Query) (chats []Chat, more bool, err error) {
	// 1. 在状态库筛选身份与类型，按值取回时忽略搜索条件。
	query := s.db.WithContext(ctx).Model(&chatRecord{})
	if q.Keys != nil {
		if len(q.Keys) == 0 {
			return nil, false, nil
		}
		keys := make([]any, 0, len(q.Keys))
		for _, key := range q.Keys {
			keys = append(keys, []any{key.InstanceID, key.ChatID})
		}
		query = query.Where(clause.IN{Column: []clause.Column{{Name: columnInstanceID}, {Name: columnChatID}}, Values: keys})
		q.Search = ""
	} else {
		if q.AdapterID != "" {
			query = query.Where(clause.Eq{Column: columnAdapterID, Value: q.AdapterID})
		}
		if q.ChatType != "" {
			query = query.Where(clause.Eq{Column: "chat_type", Value: q.ChatType})
		}
	}
	query = query.Order(clause.OrderBy{Columns: []clause.OrderByColumn{
		{Column: clause.Column{Name: columnLastSeen}, Desc: true},
		{Column: clause.Column{Name: columnInstanceID}},
		{Column: clause.Column{Name: columnChatID}},
	}})
	if q.Search == "" && q.Limit > 0 {
		query = query.Limit(q.Limit + 1)
	}
	rows, err := query.Rows()
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = rows.Close() }()

	// 2. SQLite 的 lower 只处理 ASCII；逐行匹配支持非 ASCII 名称，找到多一条后结束。
	search := strings.ToLower(q.Search)
	for rows.Next() {
		var row chatRecord
		if err := s.db.ScanRows(rows, &row); err != nil {
			return chats, false, err
		}
		if !strings.Contains(strings.ToLower(row.Title), search) && !strings.Contains(strings.ToLower(row.ChatID), search) {
			continue
		}
		if q.Limit > 0 && len(chats) == q.Limit {
			return chats, true, nil
		}
		chats = append(chats, Chat{AdapterID: row.AdapterID, ChatID: row.ChatID, ChatType: row.ChatType, Title: row.Title, InstanceID: row.InstanceID, FirstSeen: time.UnixMilli(row.FirstSeen).UTC(), LastSeen: time.UnixMilli(row.LastSeen).UTC()})
	}
	return chats, false, rows.Err()
}

// Delete 在聊天清理事务内移除目录条目。
func Delete(tx *gorm.DB, key Key) error {
	return tx.Where(&chatRecord{InstanceID: key.InstanceID, ChatID: key.ChatID}).Delete(&chatRecord{}).Error
}

// PurgeAdapterChats 清除卸载 Adapter 的聊天条目；预览时在表名后附匹配数。
func PurgeAdapterChats(db *gorm.DB, adapterID string, preview bool) ([]string, error) {
	model := &chatRecord{}
	query := db.Where(clause.Eq{Column: columnAdapterID, Value: adapterID})
	if !preview {
		return nil, query.Delete(model).Error
	}
	var count int64
	if err := query.Model(model).Count(&count).Error; err != nil || count == 0 {
		return nil, err
	}
	return []string{fmt.Sprintf("%s (%d)", model.TableName(), count)}, nil
}
