// Package usage 提供资源用量的通用时间分桶与多维度聚合查询服务。
//
// 包的组成：[Service] 扫描状态库明细并按查询声明计算总计、可选时间趋势桶及指定分组维度，
// 并为组件汇总请求者本人的用量；
// [Bounds] 按当地日历切分统计窗口。
package usage

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"github.com/AlonaBot/AlonaBot/contracts/execution"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
)

// Dimension 标识用量统计支持按需请求的分组维度。
type Dimension string

const (
	DimensionModel  Dimension = "model"
	DimensionUser   Dimension = "user"
	DimensionChat   Dimension = "chat"
	DimensionPlugin Dimension = "plugin"
	DimensionKey    Dimension = "key"
)

const usageSucceeded = "succeeded"

// Service 按时间范围、筛选条件与声明维度统计资源用量。
type Service struct {
	Store *state.Store
}

// Filter 选取时间范围 [FromMS, ToMS) 内的请求，空维度不筛选。
type Filter struct {
	FromMS     int64
	ToMS       int64
	InstanceID string
	UserID     string
	ChatID     string
	PluginID   string
	Provider   string
	Model      string
}

// Query 指定一次用量聚合的筛选条件、可选趋势桶与分组维度列表。
type Query struct {
	Filter       Filter
	Bucket       string
	Zone         *time.Location
	IncludeTrend bool
	GroupBy      []Dimension
}

// Totals 汇总一组请求；平均值为 nil 表示没有样本。
type Totals struct {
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

// Dimensions 只填写当前分组使用的维度字段。
type Dimensions struct {
	InstanceID string `json:"instance_id,omitempty"`
	UserID     string `json:"user_id,omitempty"`
	ChatID     string `json:"chat_id,omitempty"`
	PluginID   string `json:"plugin_id,omitempty"`
	Provider   string `json:"provider,omitempty"`
	Model      string `json:"model,omitempty"`
	KeyID      string `json:"key_id,omitempty"`
}

// Group 是一组维度对应的请求统计。
type Group struct {
	Dimensions
	Totals
}

// Bucket 是时间范围 [FromMS, ToMS) 内的用量。
type Bucket struct {
	FromMS int64 `json:"from"`
	ToMS   int64 `json:"to"`
	Totals
}

// Result 返回通用用量聚合结果：始终包含 totals，按查询参数返回 trend 与 groups。
type Result struct {
	Totals Totals                `json:"totals"`
	Trend  []Bucket              `json:"trend,omitempty"`
	Groups map[Dimension][]Group `json:"groups,omitempty"`
}

// ParseDimensions 解析逗号分隔的分组维度参数并去重，未知维度返回 INVALID_ARGUMENT。
func ParseDimensions(raw string) ([]Dimension, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	var out []Dimension
	seen := make(map[Dimension]bool)
	for part := range strings.SplitSeq(raw, ",") {
		dim := Dimension(strings.TrimSpace(part))
		if dim == "" {
			continue
		}
		switch dim {
		case DimensionModel, DimensionUser, DimensionChat, DimensionPlugin, DimensionKey:
		default:
			return nil, problem.Invalid("group_by must contain only model, user, chat, plugin or key")
		}
		if !seen[dim] {
			seen[dim] = true
			out = append(out, dim)
		}
	}
	return out, nil
}

// Query 执行单次有序扫描，只计算查询请求声明的趋势桶和分组维度。
func (s *Service) Query(ctx context.Context, q Query) (Result, error) {
	if q.Filter.FromMS < 0 || q.Filter.ToMS <= q.Filter.FromMS {
		return Result{}, problem.Invalid("from and to must be Unix milliseconds with from before to")
	}
	if q.IncludeTrend || q.Bucket != "" {
		if q.Bucket != "hour" && q.Bucket != "day" && q.Bucket != "month" {
			return Result{}, problem.Invalid("bucket must be hour, day or month")
		}
	}
	zone := q.Zone
	if zone == nil {
		zone = time.Local
	}

	var out Result
	if q.IncludeTrend {
		bounds, err := Bounds(ctx, q.Filter.FromMS, q.Filter.ToMS, q.Bucket, zone)
		if err != nil {
			return Result{}, err
		}
		out.Trend = make([]Bucket, len(bounds)-1)
		for i := range out.Trend {
			out.Trend[i] = Bucket{FromMS: bounds[i], ToMS: bounds[i+1]}
		}
	}

	var accumulators map[Dimension]usageGroups
	if len(q.GroupBy) > 0 {
		accumulators = make(map[Dimension]usageGroups, len(q.GroupBy))
		for _, dim := range q.GroupBy {
			switch dim {
			case DimensionModel, DimensionUser, DimensionChat, DimensionPlugin, DimensionKey:
				if _, ok := accumulators[dim]; !ok {
					accumulators[dim] = usageGroups{}
				}
			default:
				return Result{}, problem.Invalid("group_by must contain only model, user, chat, plugin or key")
			}
		}
	}

	var total, bucket usageSum
	bucketIndex := 0
	err := s.Store.ScanUsage(ctx, state.UsageFilter{
		FromMS:     q.Filter.FromMS,
		ToMS:       q.Filter.ToMS,
		InstanceID: q.Filter.InstanceID,
		UserID:     q.Filter.UserID,
		ChatID:     q.Filter.ChatID,
		PluginID:   q.Filter.PluginID,
		Provider:   q.Filter.Provider,
		Model:      q.Filter.Model,
	}, func(row *state.ModelUsage) {
		if q.IncludeTrend {
			for row.StartedAtMS >= out.Trend[bucketIndex].ToMS {
				out.Trend[bucketIndex].Totals = bucket.totals()
				bucket = usageSum{}
				bucketIndex++
			}
			bucket.add(row)
		}
		total.add(row)
		for dim, groups := range accumulators {
			groups.add(dimensionKey(dim, row), row)
		}
	})
	if err != nil {
		return Result{}, err
	}

	if q.IncludeTrend && len(out.Trend) > 0 {
		out.Trend[bucketIndex].Totals = bucket.totals()
	}
	out.Totals = total.totals()
	if len(accumulators) > 0 {
		out.Groups = make(map[Dimension][]Group, len(accumulators))
		for dim, groups := range accumulators {
			out.Groups[dim] = groups.ranked()
		}
	}
	return out, nil
}

// dimensionKey 提取单条用量记录在指定维度下的分组键。
func dimensionKey(dim Dimension, row *state.ModelUsage) Dimensions {
	switch dim {
	case DimensionModel:
		return Dimensions{Provider: row.Provider, Model: row.Model}
	case DimensionUser:
		return Dimensions{InstanceID: row.InstanceID, UserID: row.UserID}
	case DimensionChat:
		return Dimensions{InstanceID: row.InstanceID, ChatID: row.ChatID}
	case DimensionPlugin:
		return Dimensions{PluginID: row.PluginID}
	case DimensionKey:
		return Dimensions{Provider: row.Provider, KeyID: row.KeyID}
	default:
		return Dimensions{}
	}
}

// usageSum 以整数累计毫秒和用量，输出时才计算平均值。
type usageSum struct {
	Totals
	delta, duration int64
}

// add 将一次请求计入总数，只有明确上报的字段才计入样本。
func (sum *usageSum) add(row *state.ModelUsage) {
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
func (sum *usageSum) totals() Totals {
	out := sum.Totals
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

type usageGroups map[Dimensions]*usageSum

// add 将当前请求计入对应分组。
func (groups usageGroups) add(key Dimensions, row *state.ModelUsage) {
	sum := groups[key]
	if sum == nil {
		sum = &usageSum{}
		groups[key] = sum
	}
	sum.add(row)
}

// ranked 按请求数降序排列，同数按分组维度升序。
func (groups usageGroups) ranked() []Group {
	out := make([]Group, 0, len(groups))
	for key, sum := range groups {
		out = append(out, Group{key, sum.totals()})
	}
	slices.SortFunc(out, func(a, b Group) int {
		return cmp.Or(
			cmp.Compare(b.Requests, a.Requests),
			cmp.Compare(a.InstanceID, b.InstanceID), cmp.Compare(a.UserID, b.UserID),
			cmp.Compare(a.ChatID, b.ChatID), cmp.Compare(a.PluginID, b.PluginID),
			cmp.Compare(a.Provider, b.Provider), cmp.Compare(a.Model, b.Model), cmp.Compare(a.KeyID, b.KeyID),
		)
	})
	return out
}

// Bounds 按当地日历（整点、整天或自然月）切分 [from,to)，保留重复小时，跳过不存在的日期。
func Bounds(ctx context.Context, from, to int64, bucket string, zone *time.Location) ([]int64, error) {
	bounds := []int64{from}
	end := time.UnixMilli(to)
	for at := time.UnixMilli(from).In(zone); at.Before(end); {
		if err := ctx.Err(); err != nil {
			return nil, err
		}

		// 在独立日历上求下一边界，用当前时区段的偏移还原为实际时刻。
		y, m, d := at.Date()
		var target time.Time
		switch bucket {
		case "month":
			target = time.Date(y, m+1, 1, 0, 0, 0, 0, time.UTC)
		case "day":
			target = time.Date(y, m, d+1, 0, 0, 0, 0, time.UTC)
		default:
			target = time.Date(y, m, d, at.Hour()+1, 0, 0, 0, time.UTC)
		}
		_, offset := at.Zone()
		next := target.Add(-time.Duration(offset) * time.Second).In(zone)

		// 边界前发生跳时，先走到切换点；同一天或同一月内的切换无需切分对应桶。
		if _, change := at.ZoneBounds(); change.After(at) && !change.After(next) {
			next = change.In(zone)
			if bucket == "day" && next.Year() == y && next.YearDay() == at.YearDay() {
				at = next
				continue
			}
			if bucket == "month" && next.Year() == y && next.Month() == m {
				at = next
				continue
			}
		}
		if !next.Before(end) {
			break
		}
		bounds = append(bounds, next.UnixMilli())
		at = next
	}
	return append(bounds, to), nil
}
