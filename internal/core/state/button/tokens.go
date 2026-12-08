package button

import (
	"context"
	"errors"

	"github.com/AlonaBot/AlonaBot/internal/core/state/database"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Token 保存按钮的用途、路由、代次、目标及插件 JSON 值或确认记录 ID。
// 期限以 Unix 毫秒保存，Session 重启不会改变记录。
type Token struct {
	Token               string `gorm:"column:token;primaryKey"`
	Purpose             string `gorm:"column:purpose"` // plugin 绑定插件路由，confirm 绑定 Core 确认记录
	PluginID            string `gorm:"column:plugin_id"`
	RouteID             string `gorm:"column:route_id"`
	ActionID            string `gorm:"column:action_id"`
	ActionSchemaVersion uint32 `gorm:"column:action_schema_version"`
	GenerationID        string `gorm:"column:generation_id"`
	AdapterID           string `gorm:"column:adapter_id"`
	InstanceID          string `gorm:"column:instance_id"`
	AccountID           string `gorm:"column:account_id"`
	ChatID              string `gorm:"column:chat_id"`
	ThreadID            string `gorm:"column:thread_id"` // 空串表示无话题，与 Target.GetThreadId 一致
	Value               string `gorm:"column:value"`
	ExpiresAt           int64  `gorm:"column:expires_at"` // Unix 毫秒
}

// TableName 指定按钮映射表。
func (Token) TableName() string { return "button_token" }

// Put 在同一事务中插入整条消息的按钮，任一失败均回滚。
func (s *Store) Put(ctx context.Context, tokens []Token) error {
	return database.Transaction(ctx, s.db, func(tx *gorm.DB) error { return tx.Create(&tokens).Error })
}

// Get 按精确 token 读取映射，缺失时返回 database.ErrNotFound。
func (s *Store) Get(ctx context.Context, token string) (Token, error) {
	var row Token
	err := s.db.WithContext(ctx).Where(clause.Eq{Column: clause.PrimaryColumn, Value: token}).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return row, database.ErrNotFound
	}
	return row, err
}

// RevokeConfirmTokens 删除同一确认记录的两枚 token。
func (s *Store) RevokeConfirmTokens(ctx context.Context, recordID string) error {
	if recordID == "" {
		return errors.New("empty confirmation record ID")
	}
	return s.db.WithContext(ctx).Where(&Token{Purpose: "confirm", Value: recordID}).Delete(&Token{}).Error
}

// PurgePlugin 清除卸载插件的按钮映射；预览时只列出存在匹配记录的表。
func PurgePlugin(db *gorm.DB, pluginID string, preview bool) ([]string, error) {
	model := &Token{}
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

// DeleteGenerationTokens 在回收代次的事务内删除引用该代次的按钮。
func DeleteGenerationTokens(tx *gorm.DB, generationID string) error {
	return tx.Where(&Token{GenerationID: generationID}).Delete(&Token{}).Error
}
