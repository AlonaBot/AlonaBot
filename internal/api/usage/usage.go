// Package usage 提供资源用量的通用多维度统计管理入口。
package usage

import (
	"net/http"
	"strconv"
	"time"

	"github.com/AlonaBot/AlonaBot/internal/api/internal/response"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
	coreusage "github.com/AlonaBot/AlonaBot/internal/core/usage"
)

// Summary 按请求声明的筛选条件、可选趋势桶与分组维度返回资源用量统计。
func (s *Handler) Summary(w http.ResponseWriter, r *http.Request) {
	// 1. 解析时间范围、可选趋势开关、时间粒度、时区与分组维度。
	q := r.URL.Query()
	from, fromErr := strconv.ParseInt(q.Get("from"), 10, 64)
	to, toErr := strconv.ParseInt(q.Get("to"), 10, 64)
	if fromErr != nil || toErr != nil || from < 0 || to <= from {
		response.Respond(w, nil, problem.Invalid("from and to must be Unix milliseconds with from before to"))
		return
	}
	bucket := q.Get("bucket")
	includeTrend := bucket != ""
	if rawTrend := q.Get("trend"); rawTrend != "" {
		parsed, err := strconv.ParseBool(rawTrend)
		if err != nil {
			response.Respond(w, nil, problem.Invalid("trend must be true or false"))
			return
		}
		includeTrend = parsed
	}
	if includeTrend || bucket != "" {
		if bucket != "hour" && bucket != "day" && bucket != "month" {
			response.Respond(w, nil, problem.Invalid("bucket must be hour, day or month"))
			return
		}
	}
	zone := time.Local
	if name := q.Get("timezone"); name != "" {
		var err error
		if zone, err = time.LoadLocation(name); err != nil {
			response.Respond(w, nil, problem.Invalid("timezone must be an IANA name"))
			return
		}
	}
	dims, err := coreusage.ParseDimensions(q.Get("group_by"))
	if err != nil {
		response.Respond(w, nil, err)
		return
	}

	// 2. 委托领域服务按需执行单次有序扫描与聚合。
	out, err := s.Service.Query(r.Context(), coreusage.Query{
		Filter: coreusage.Filter{
			FromMS:     from,
			ToMS:       to,
			InstanceID: q.Get("instance"),
			UserID:     q.Get("user"),
			ChatID:     q.Get("chat"),
			PluginID:   q.Get("plugin"),
			Provider:   q.Get("provider"),
			Model:      q.Get("model"),
		},
		Bucket:       bucket,
		Zone:         zone,
		IncludeTrend: includeTrend,
		GroupBy:      dims,
	})
	response.Respond(w, out, err)
}
