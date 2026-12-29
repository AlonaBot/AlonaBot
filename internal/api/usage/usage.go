// Package usage 提供资源用量的管理入口。
package usage

import (
	"net/http"
	"strconv"
	"time"

	"github.com/AlonaBot/AlonaBot/internal/api/internal/response"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
	coreusage "github.com/AlonaBot/AlonaBot/internal/core/usage"
)

// Summary 一次返回统计页需要的全部图表数据；数据来自状态库，不依赖文件日志和追踪库。
func (s *Handler) Summary(w http.ResponseWriter, r *http.Request) {
	// 1. 解析范围、粒度与时区，时区缺省取 Core 本地时区。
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

	// 2. 委托领域服务按当地时间边界与筛选维度汇总图表数据。
	filter := coreusage.Filter{
		FromMS:     from,
		ToMS:       to,
		InstanceID: q.Get("instance"),
		UserID:     q.Get("user"),
		ChatID:     q.Get("chat"),
		PluginID:   q.Get("plugin"),
		Provider:   q.Get("provider"),
		Model:      q.Get("model"),
	}
	out, err := s.Service.Summary(r.Context(), filter, bucket, zone)
	response.Respond(w, out, err)
}
