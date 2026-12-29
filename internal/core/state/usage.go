package state

import (
	"cmp"
	"context"
	"errors"
	"reflect"
	"slices"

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
	Status            string `gorm:"column:status"` // 组件上报的请求结果，succeeded 计为成功。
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
	if err := db.Where(clause.Eq{Column: clause.PrimaryColumn, Value: usage.ID}).Take(&existing).Error; err != nil {
		return err
	}
	if !reflect.DeepEqual(existing, usage) {
		return ErrUsageConflict
	}
	return nil
}

// UsageFilter 选取时间范围 [FromMS, ToMS) 内的请求，空维度不筛选。
type UsageFilter struct {
	FromMS, ToMS                                          int64
	InstanceID, UserID, ChatID, PluginID, Provider, Model string
}

const (
	usageTime     = "started_at_ms"
	usageInstance = "instance_id"
	usageUser     = "user_id"
	usageChat     = "chat_id"
	usagePlugin   = "plugin_id"
	usageProvider = "provider"
	usageModel    = "model"
)

// ScanUsage 按请求时间升序遍历同一个快照，visit 仅在本次调用期间持有当前行。
func (s *Store) ScanUsage(ctx context.Context, f UsageFilter, visit func(*ModelUsage)) (err error) {
	// 1. 只读取统计列，按时间索引或实例与用户的联合索引查找。
	query := s.db.WithContext(ctx).Model(&ModelUsage{}).
		Select([]string{
			usageTime, usageInstance, usageUser, usageChat, usagePlugin, usageProvider, usageModel,
			"key_id", "status", "fallback_reason", "rate_limited", "cooldown_ms", "first_delta_ms", "duration_ms",
			"input_tokens", "output_tokens", "reasoning_tokens", "cache_read_tokens", "cache_write_tokens",
		}).
		Where(clause.Gte{Column: usageTime, Value: f.FromMS}).
		Where(clause.Lt{Column: usageTime, Value: f.ToMS}).
		Order(clause.OrderByColumn{Column: clause.Column{Name: usageTime}})
	for _, dim := range []struct{ column, value string }{
		{usageInstance, f.InstanceID}, {usageUser, f.UserID}, {usageChat, f.ChatID},
		{usagePlugin, f.PluginID}, {usageProvider, f.Provider}, {usageModel, f.Model},
	} {
		if dim.value != "" {
			query = query.Where(clause.Eq{Column: dim.column, Value: dim.value})
		}
	}

	// 2. 复用单行缓冲；查询失败时丢弃本次统计。
	rows, err := query.Rows()
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	var row ModelUsage
	for rows.Next() {
		if err := query.ScanRows(rows, &row); err != nil {
			return err
		}
		visit(&row)
	}
	return rows.Err()
}

// ErrUsageIdentity 表示父调用缺少可用于隔离用量的身份。
var ErrUsageIdentity = errors.New("parent invocation has no user")

// UserUsage 只汇总指定实例与用户的请求及实际模型分布，拒绝空身份。
func (s *Store) UserUsage(ctx context.Context, instance, user string, request execution.UsageRequest) (execution.UsageResponse, error) {
	if instance == "" || user == "" {
		return execution.UsageResponse{}, ErrUsageIdentity
	}
	type modelKey struct{ provider, model string }
	type modelAccum struct {
		requests int64
		tokens   execution.TokenTotals
	}
	addTokens := func(t *execution.TokenTotals, row *ModelUsage) {
		add := func(value *int, total, reported *int64) {
			if value != nil {
				*total += int64(*value)
				(*reported)++
			}
		}
		add(row.InputTokens, &t.Input, &t.InputReported)
		add(row.OutputTokens, &t.Output, &t.OutputReported)
		add(row.ReasoningTokens, &t.Reasoning, &t.ReasoningReported)
		add(row.CacheReadTokens, &t.CacheRead, &t.CacheReadReported)
		add(row.CacheWriteTokens, &t.CacheWrite, &t.CacheWriteReported)
	}

	var totalRequests int64
	var totalTokens execution.TokenTotals
	byModel := make(map[modelKey]*modelAccum)
	filter := UsageFilter{FromMS: request.FromMS, ToMS: request.ToMS, InstanceID: instance, UserID: user}
	err := s.ScanUsage(ctx, filter, func(row *ModelUsage) {
		totalRequests++
		addTokens(&totalTokens, row)
		key := modelKey{row.Provider, row.Model}
		acc := byModel[key]
		if acc == nil {
			acc = &modelAccum{}
			byModel[key] = acc
		}
		acc.requests++
		addTokens(&acc.tokens, row)
	})
	if err != nil {
		return execution.UsageResponse{}, err
	}
	out := execution.UsageResponse{
		Requests: totalRequests,
		Tokens:   totalTokens,
		Models:   make([]execution.ModelTotals, 0, len(byModel)),
	}
	for key, acc := range byModel {
		out.Models = append(out.Models, execution.ModelTotals{
			Provider: key.provider,
			Model:    key.model,
			Requests: acc.requests,
			Tokens:   acc.tokens,
		})
	}
	slices.SortFunc(out.Models, func(a, b execution.ModelTotals) int {
		return cmp.Or(
			cmp.Compare(b.Requests, a.Requests),
			cmp.Compare(a.Provider, b.Provider),
			cmp.Compare(a.Model, b.Model),
		)
	})
	return out, nil
}
