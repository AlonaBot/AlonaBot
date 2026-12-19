package state

import (
	"context"
	"errors"
	"reflect"

	"github.com/AlonaBot/AlonaBot/contracts/execution"
	"gorm.io/gorm/clause"
)

// ModelUsage 只保存单次请求的统计维度和计数，独立于日志、正文及其清理周期。
type ModelUsage struct {
	ID                string `gorm:"column:id;primaryKey"`
	TraceID           string `gorm:"column:trace_id"`
	RunID             string `gorm:"column:run_id"`
	TurnID            string `gorm:"column:turn_id"`
	InstanceID        string `gorm:"column:instance_id"`
	AccountID         string `gorm:"column:account_id"`
	UserID            string `gorm:"column:user_id"`
	ChatID            string `gorm:"column:chat_id"`
	PluginID          string `gorm:"column:plugin_id"`
	ProfileID         string `gorm:"column:profile_id"`
	StartedAtMS       int64  `gorm:"column:started_at_ms"`
	DurationMS        int64  `gorm:"column:duration_ms"`
	Status            string `gorm:"column:status"`
	ErrorCode         string `gorm:"column:error_code"`
	execution.Attempt `gorm:"embedded"`
}

// TableName 指定独立的长期用量表。
func (ModelUsage) TableName() string { return "model_usage" }

// ErrUsageConflict 表示同一请求 ID 已用于不同的模型请求。
var ErrUsageConflict = errors.New("model request ID conflicts with existing usage")

// RecordUsage 写入一次请求的用量；重发内容须与首次一致，否则返回 ErrUsageConflict。
func (s *Store) RecordUsage(ctx context.Context, usage ModelUsage) error {
	db := s.db.WithContext(ctx)
	result := db.Clauses(clause.OnConflict{DoNothing: true}).Create(&usage)
	if result.Error != nil || result.RowsAffected != 0 {
		return result.Error
	}
	var existing ModelUsage
	if err := db.Where("id = ?", usage.ID).Take(&existing).Error; err != nil {
		return err
	}
	if !reflect.DeepEqual(existing, usage) {
		return ErrUsageConflict
	}
	return nil
}
