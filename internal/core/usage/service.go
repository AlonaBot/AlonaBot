// Package usage 提供资源用量的时间分桶与汇总查询服务。
//
// 包的组成：[Service] 委托状态库按筛选维度汇总请求统计，[Filter] 与 [Summary] 定义查询边界，
// [Bounds] 按当地日历切分统计窗口。
package usage

import (
	"context"
	"time"

	"github.com/AlonaBot/AlonaBot/internal/core/problem"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
)

// Service 按时间范围与筛选维度统计资源用量。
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

// Summary 汇总同一次扫描中的全部图表。
type Summary = state.UsageSummary

// Summary 按指定时间桶与时区返回筛选范围内的资源用量统计。
func (s *Service) Summary(ctx context.Context, filter Filter, bucket string, zone *time.Location) (Summary, error) {
	if filter.FromMS < 0 || filter.ToMS <= filter.FromMS {
		return Summary{}, problem.Invalid("from and to must be Unix milliseconds with from before to")
	}
	if bucket != "hour" && bucket != "day" && bucket != "month" {
		return Summary{}, problem.Invalid("bucket must be hour, day or month")
	}
	if zone == nil {
		zone = time.Local
	}

	bounds, err := Bounds(ctx, filter.FromMS, filter.ToMS, bucket, zone)
	if err != nil {
		return Summary{}, err
	}
	return s.Store.SummarizeUsage(ctx, state.UsageFilter{
		FromMS:     filter.FromMS,
		ToMS:       filter.ToMS,
		InstanceID: filter.InstanceID,
		UserID:     filter.UserID,
		ChatID:     filter.ChatID,
		PluginID:   filter.PluginID,
		Provider:   filter.Provider,
		Model:      filter.Model,
	}, bounds)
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
