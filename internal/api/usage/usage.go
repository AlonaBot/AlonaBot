// Package usage 提供资源用量的管理入口。
package usage

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/AlonaBot/AlonaBot/internal/api/internal/response"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
)

// Summary 一次返回统计页需要的全部图表数据；数据来自状态库，不依赖文件日志和追踪库。
func (s *Handler) Summary(w http.ResponseWriter, r *http.Request) {
	// 1. 解析范围与筛选，时区缺省取 Core 本地时区。
	q := r.URL.Query()
	from, fromErr := strconv.ParseInt(q.Get("from"), 10, 64)
	to, toErr := strconv.ParseInt(q.Get("to"), 10, 64)
	if fromErr != nil || toErr != nil || from < 0 || to <= from {
		response.Respond(w, nil, problem.Invalid("from and to must be Unix milliseconds with from before to"))
		return
	}
	bucket := q.Get("bucket")
	if bucket != "hour" && bucket != "day" && bucket != "month" {
		response.Respond(w, nil, problem.Invalid("bucket must be hour, day or month"))
		return
	}
	zone := time.Local
	if name := q.Get("timezone"); name != "" {
		var err error
		if zone, err = time.LoadLocation(name); err != nil {
			response.Respond(w, nil, problem.Invalid("timezone must be an IANA name"))
			return
		}
	}
	filter := state.UsageFilter{FromMS: from, ToMS: to, InstanceID: q.Get("instance"), UserID: q.Get("user"), ChatID: q.Get("chat"),
		PluginID: q.Get("plugin"), Provider: q.Get("provider"), Model: q.Get("model")}

	// 2. 先计算当地时间边界，再从同一个快照生成所有图表。
	bounds, err := usageBounds(r.Context(), from, to, bucket, zone)
	if err != nil {
		response.Respond(w, nil, err)
		return
	}
	out, err := s.Store.SummarizeUsage(r.Context(), filter, bounds)
	response.Respond(w, out, err)
}

// usageBounds 按当地日历（整点、整天或自然月）切分 [from,to)，保留重复小时，跳过不存在的日期。
func usageBounds(ctx context.Context, from, to int64, bucket string, zone *time.Location) ([]int64, error) {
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
