package conversation

import (
	"cmp"
	"context"
	"errors"
	"math"
	"slices"
	"time"

	"github.com/AlonaBot/AlonaBot/internal/core/state/database"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const columnSeq = "seq"

// errEmptyKey 表示会话状态操作缺少会话键。
var errEmptyKey = errors.New("conversation key is required")

type entryRecord struct {
	Entry           `gorm:"embedded"`
	PluginID        string `gorm:"column:plugin_id;primaryKey"`
	ConversationKey string `gorm:"column:conversation_key;primaryKey"`
	CreatedAt       int64  `gorm:"column:created_at;autoCreateTime:false"` // 毫秒
}

// TableName 返回持久会话条目使用的表名。
func (entryRecord) TableName() string { return "conversation_entry" }

// Entry 保存会话内的连续序号和原样 JSON 条目。
type Entry struct {
	Seq       uint64 `gorm:"column:seq;primaryKey;autoIncrement:false"`
	EntryJSON string `gorm:"column:entry_json"`
}

// Summary 汇总一个会话的条目数量、末尾序号和最后追加时间。
type Summary struct {
	Key       string
	Entries   int
	LastSeq   uint64
	UpdatedAt time.Time
}

// Append 在一个事务内按输入顺序追加，返回提交后的末尾序号。
func (s *Store) Append(ctx context.Context, pluginID, key string, entries []string) (lastSeq uint64, err error) {
	if pluginID == "" {
		return 0, database.ErrEmptyPluginID
	}
	if key == "" {
		return 0, errEmptyKey
	}

	err = database.Transaction(ctx, s.db, func(tx *gorm.DB) error {
		// 单连接在事务期间独占，读末尾和写入之间不会穿插其他追加。
		var last entryRecord
		err := tx.Where(&entryRecord{PluginID: pluginID, ConversationKey: key}).
			Order(clause.OrderByColumn{Column: clause.Column{Name: columnSeq}, Desc: true}).Take(&last).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		lastSeq = last.Seq
		createdAt := time.Now().UnixMilli()
		for _, entry := range entries {
			lastSeq++
			if err := tx.Create(&entryRecord{Entry: Entry{Seq: lastSeq, EntryJSON: entry}, PluginID: pluginID, ConversationKey: key, CreatedAt: createdAt}).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return lastSeq, nil
}

// List 按序号升序读取 seq >= fromSeq 的条目，至多返回 limit 条。
func (s *Store) List(ctx context.Context, pluginID, key string, fromSeq uint64, limit int) ([]Entry, error) {
	if pluginID == "" {
		return nil, database.ErrEmptyPluginID
	}
	if key == "" {
		return nil, errEmptyKey
	}

	// SQLite INTEGER 的序号最大为 MaxInt64，更大的起点没有匹配条目。
	if fromSeq > math.MaxInt64 {
		return nil, nil
	}
	var entries []Entry
	err := s.db.WithContext(ctx).Model(&entryRecord{}).Where(&entryRecord{PluginID: pluginID, ConversationKey: key}).
		Where(clause.Gte{Column: clause.Column{Name: columnSeq}, Value: fromSeq}).
		Order(clause.OrderByColumn{Column: clause.Column{Name: columnSeq}}).Limit(limit).Find(&entries).Error
	if err != nil || len(entries) == 0 {
		return nil, err
	}
	return entries, nil
}

// Clear 删除该插件指定会话的全部条目；不存在时也成功。
func (s *Store) Clear(ctx context.Context, pluginID, key string) error {
	if pluginID == "" {
		return database.ErrEmptyPluginID
	}
	if key == "" {
		return errEmptyKey
	}

	return s.db.WithContext(ctx).Where(&entryRecord{PluginID: pluginID, ConversationKey: key}).Delete(&entryRecord{}).Error
}

// Summaries 按会话键字典序返回该插件的非空会话摘要。
func (s *Store) Summaries(ctx context.Context, pluginID string) ([]Summary, error) {
	if pluginID == "" {
		return nil, database.ErrEmptyPluginID
	}

	var rows []struct {
		ConversationKey string
		Seq             uint64
		CreatedAt       int64
	}
	if err := s.db.WithContext(ctx).Model(&entryRecord{}).
		Where(&entryRecord{PluginID: pluginID}).Find(&rows).Error; err != nil {
		return nil, err
	}
	byKey := make(map[string]Summary)
	for _, row := range rows {
		summary, exists := byKey[row.ConversationKey]
		summary.Key = row.ConversationKey
		summary.Entries++
		summary.LastSeq = max(summary.LastSeq, row.Seq)
		if !exists || row.CreatedAt > summary.UpdatedAt.UnixMilli() {
			summary.UpdatedAt = time.UnixMilli(row.CreatedAt)
		}
		byKey[row.ConversationKey] = summary
	}
	var summaries []Summary
	for _, summary := range byKey {
		summaries = append(summaries, summary)
	}
	slices.SortFunc(summaries, func(a, b Summary) int { return cmp.Compare(a.Key, b.Key) })
	return summaries, nil
}

// PurgePlugin 清除卸载插件的会话条目；预览时只列出存在匹配记录的表。
func PurgePlugin(db *gorm.DB, pluginID string, preview bool) ([]string, error) {
	model := &entryRecord{}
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
