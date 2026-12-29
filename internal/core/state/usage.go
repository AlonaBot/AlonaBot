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

// UsageTotals 汇总一组请求；平均值为 nil 表示没有样本。
type UsageTotals struct {
	Requests          int64                 `json:"requests"`
	Succeeded         int64                 `json:"succeeded"`
	Fallbacks         int64                 `json:"fallbacks"`
	RateLimited       int64                 `json:"rate_limited"`
	Cooldowns         int64                 `json:"cooldowns"`
	FirstDeltaSamples int64                 `json:"first_delta_samples"`
	DurationSamples   int64                 `json:"duration_samples"`
	FirstDeltaMS      *float64              `json:"first_delta_ms"`
	DurationMS        *float64              `json:"duration_ms"`
	Tokens            execution.TokenTotals `json:"tokens"`
}

// usageDimensions 只填写当前分组使用的维度。
type usageDimensions struct {
	InstanceID string `json:"instance_id,omitempty"`
	UserID     string `json:"user_id,omitempty"`
	ChatID     string `json:"chat_id,omitempty"`
	PluginID   string `json:"plugin_id,omitempty"`
	Provider   string `json:"provider,omitempty"`
	Model      string `json:"model,omitempty"`
	KeyID      string `json:"key_id,omitempty"`
}

// UsageGroup 是一组维度对应的请求统计。
type UsageGroup struct {
	usageDimensions
	UsageTotals
}

// UsageBucket 是时间范围 [FromMS, ToMS) 内的用量。
type UsageBucket struct {
	FromMS int64 `json:"from"`
	ToMS   int64 `json:"to"`
	UsageTotals
}

// UsageSummary 汇总同一次扫描中的全部图表。
type UsageSummary struct {
	Totals  UsageTotals   `json:"totals"`
	Trend   []UsageBucket `json:"trend"`
	Models  []UsageGroup  `json:"models"`
	Users   []UsageGroup  `json:"users"`
	Chats   []UsageGroup  `json:"chats"`
	Plugins []UsageGroup  `json:"plugins"`
	Keys    []UsageGroup  `json:"keys"`
}

const (
	usageTime      = "started_at_ms"
	usageInstance  = "instance_id"
	usageUser      = "user_id"
	usageChat      = "chat_id"
	usagePlugin    = "plugin_id"
	usageProvider  = "provider"
	usageModel     = "model"
	usageSucceeded = "succeeded"
)

// scanUsage 按请求时间升序遍历同一个快照，visit 仅在本次调用期间持有当前行。
func (s *Store) scanUsage(ctx context.Context, f UsageFilter, visit func(*ModelUsage)) (err error) {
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

// usageSum 以整数累计毫秒和用量，输出时才计算平均值。
type usageSum struct {
	UsageTotals
	delta, duration int64
}

// add 将一次请求计入总数，只有明确上报的字段才计入样本。
func (sum *usageSum) add(row *ModelUsage) {
	sum.Requests++
	if row.Status == usageSucceeded {
		sum.Succeeded++
	}
	if row.FallbackReason != "" {
		sum.Fallbacks++
	}
	if row.RateLimited {
		sum.RateLimited++
	}
	if row.CooldownMS != nil {
		sum.Cooldowns++
	}
	if row.FirstDeltaMS != nil {
		sum.delta += *row.FirstDeltaMS
		sum.FirstDeltaSamples++
	}
	sum.duration += row.DurationMS
	sum.DurationSamples++

	t := &sum.Tokens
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

// totals 返回统计结果，空样本的平均值保留 nil。
func (sum *usageSum) totals() UsageTotals {
	out := sum.UsageTotals
	if out.FirstDeltaSamples > 0 {
		avg := float64(sum.delta) / float64(out.FirstDeltaSamples)
		out.FirstDeltaMS = &avg
	}
	if out.DurationSamples > 0 {
		avg := float64(sum.duration) / float64(out.DurationSamples)
		out.DurationMS = &avg
	}
	return out
}

type usageGroups map[usageDimensions]*usageSum

// add 将当前请求计入对应分组。
func (groups usageGroups) add(key usageDimensions, row *ModelUsage) {
	sum := groups[key]
	if sum == nil {
		sum = &usageSum{}
		groups[key] = sum
	}
	sum.add(row)
}

// ranked 按请求数降序排列，同数按分组维度升序。
func (groups usageGroups) ranked() []UsageGroup {
	out := make([]UsageGroup, 0, len(groups))
	for key, sum := range groups {
		out = append(out, UsageGroup{key, sum.totals()})
	}
	slices.SortFunc(out, func(a, b UsageGroup) int {
		return cmp.Or(
			cmp.Compare(b.Requests, a.Requests),
			cmp.Compare(a.InstanceID, b.InstanceID), cmp.Compare(a.UserID, b.UserID),
			cmp.Compare(a.ChatID, b.ChatID), cmp.Compare(a.PluginID, b.PluginID),
			cmp.Compare(a.Provider, b.Provider), cmp.Compare(a.Model, b.Model), cmp.Compare(a.KeyID, b.KeyID),
		)
	})
	return out
}

// SummarizeUsage 按覆盖整个筛选区间的升序边界汇总，保留无请求的桶。
func (s *Store) SummarizeUsage(ctx context.Context, f UsageFilter, bounds []int64) (UsageSummary, error) {
	// 1. 时间有序，跨桶时即可结算前一个桶。
	out := UsageSummary{Trend: make([]UsageBucket, len(bounds)-1)}
	for i := range out.Trend {
		out.Trend[i] = UsageBucket{FromMS: bounds[i], ToMS: bounds[i+1]}
	}
	models, users, chats, plugins, keys := usageGroups{}, usageGroups{}, usageGroups{}, usageGroups{}, usageGroups{}
	var total, bucket usageSum
	i := 0
	err := s.scanUsage(ctx, f, func(row *ModelUsage) {
		for row.StartedAtMS >= out.Trend[i].ToMS {
			out.Trend[i].UsageTotals = bucket.totals()
			bucket = usageSum{}
			i++
		}
		total.add(row)
		bucket.add(row)
		models.add(usageDimensions{Provider: row.Provider, Model: row.Model}, row)
		users.add(usageDimensions{InstanceID: row.InstanceID, UserID: row.UserID}, row)
		chats.add(usageDimensions{InstanceID: row.InstanceID, ChatID: row.ChatID}, row)
		plugins.add(usageDimensions{PluginID: row.PluginID}, row)
		keys.add(usageDimensions{Provider: row.Provider, KeyID: row.KeyID}, row)
	})
	if err != nil {
		return UsageSummary{}, err
	}

	// 2. 释放读连接后再排列各榜单。
	out.Trend[i].UsageTotals = bucket.totals()
	out.Totals = total.totals()
	out.Models, out.Users, out.Chats, out.Plugins, out.Keys = models.ranked(), users.ranked(), chats.ranked(), plugins.ranked(), keys.ranked()
	return out, nil
}

// ErrUsageIdentity 表示父调用缺少可用于隔离用量的身份。
var ErrUsageIdentity = errors.New("parent invocation has no user")

// UserUsage 只汇总指定实例与用户的请求及实际模型分布，拒绝空身份。
func (s *Store) UserUsage(ctx context.Context, instance, user string, request execution.UsageRequest) (execution.UsageResponse, error) {
	if instance == "" || user == "" {
		return execution.UsageResponse{}, ErrUsageIdentity
	}
	var total usageSum
	models := usageGroups{}
	filter := UsageFilter{FromMS: request.FromMS, ToMS: request.ToMS, InstanceID: instance, UserID: user}
	err := s.scanUsage(ctx, filter, func(row *ModelUsage) {
		total.add(row)
		models.add(usageDimensions{Provider: row.Provider, Model: row.Model}, row)
	})
	if err != nil {
		return execution.UsageResponse{}, err
	}
	out := execution.UsageResponse{Requests: total.Requests, Tokens: total.Tokens, Models: make([]execution.ModelTotals, 0, len(models))}
	for _, g := range models.ranked() {
		out.Models = append(out.Models, execution.ModelTotals{Provider: g.Provider, Model: g.Model, Requests: g.Requests, Tokens: g.Tokens})
	}
	return out, nil
}
