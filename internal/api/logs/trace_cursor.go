package logs

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	input "github.com/AlonaBot/AlonaBot/internal/api/internal/request"
	logadmin "github.com/AlonaBot/AlonaBot/internal/core/logging/admin"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
	"github.com/AlonaBot/AlonaBot/internal/core/tracing"
)

const (
	traceCursorVersion  = 1
	tracePageLimit      = 50
	tracePageMultiplier = 10
)

type traceCursor struct {
	Version   int               `json:"version"`
	Watermark tracing.Watermark `json:"watermark"`
	Scope     string            `json:"scope,omitempty"`
	Anchor    *tracing.Key      `json:"anchor,omitempty"`
	Previous  bool              `json:"previous,omitempty"`
}

// encodeTraceCursor 将游标包装为可安全传递的 URL 参数或 SSE ID。
func encodeTraceCursor(cursor traceCursor) string {
	cursor.Version = traceCursorVersion
	encoded, _ := json.Marshal(cursor) // 游标只含可直接编码的值。
	return base64.RawURLEncoding.EncodeToString(encoded)
}

// decodeTraceCursor 校验位置游标的公共边界。
func decodeTraceCursor(value string) (traceCursor, error) {
	var cursor traceCursor
	body, err := base64.RawURLEncoding.Strict().DecodeString(value)
	if err != nil {
		return cursor, problem.Invalid("invalid trace cursor encoding")
	}
	if err := json.Unmarshal(body, &cursor); err != nil {
		return cursor, problem.Invalid("invalid trace cursor JSON")
	}
	id, err := input.TraceID(cursor.Watermark.Epoch)
	if err != nil || id != cursor.Watermark.Epoch || cursor.Version != traceCursorVersion || cursor.Watermark.Seq < 0 || cursor.Watermark.LocationRevision < 0 {
		return cursor, problem.Invalid("invalid trace cursor watermark")
	}
	return cursor, nil
}

// allowedTraceParameters 验证查询字段名、空值与重复参数。
func allowedTraceParameters(query url.Values, single, repeated []string) error {
	for name, values := range query {
		if !slices.Contains(single, name) && !slices.Contains(repeated, name) {
			return problem.Invalid("unknown query parameter: " + name)
		}
		if slices.Contains(single, name) && len(values) != 1 {
			return problem.Invalid("query parameter must occur once: " + name)
		}
		for _, value := range values {
			if value == "" && name != "q" {
				return problem.Invalid("empty query parameter: " + name)
			}
		}
	}
	return nil
}

// pageLimit 复用管理分页的调优值和有效上限。
func (s *Handler) pageLimit(query url.Values) (int, error) {
	limit := tracePageLimit
	if query.Has("limit") {
		var err error
		limit, err = strconv.Atoi(query.Get("limit"))
		if err != nil || limit <= 0 {
			return 0, problem.Invalid("limit must be a valid pagination integer")
		}
	}
	return min(limit, s.Options.PageSize()*tracePageMultiplier), nil
}

// canonicalStrings 去重排序可重复的筛选条件。
func canonicalStrings(values []string) []string {
	slices.Sort(values)
	return slices.Compact(values)
}

// traceTimeWindow 解析共享的半开时间窗和 Core 本地日期。
func traceTimeWindow(query url.Values) (*int64, *int64, error) {
	var from, to *int64
	if query.Has("date") {
		if query.Has("from") || query.Has("to") {
			return nil, nil, problem.Invalid("date is incompatible with from and to")
		}
		date, err := time.ParseInLocation(logDateLayout, query.Get("date"), time.Local)
		if err != nil {
			return nil, nil, problem.Invalid("date must be YYYY-MM-DD: " + err.Error())
		}
		if !time.Unix(0, date.UnixNano()).Equal(date) || !time.Unix(0, date.AddDate(0, 0, 1).UnixNano()).Equal(date.AddDate(0, 0, 1)) {
			return nil, nil, problem.Invalid("date exceeds the supported time range")
		}
		start, end := date.UnixNano(), date.AddDate(0, 0, 1).UnixNano()
		return &start, &end, nil
	}

	for _, arg := range []struct {
		name string
		out  **int64
	}{{"from", &from}, {"to", &to}} {
		if !query.Has(arg.name) {
			continue
		}
		t, err := time.Parse(time.RFC3339Nano, query.Get(arg.name))
		if err != nil {
			return nil, nil, problem.Invalid(arg.name + " must be RFC3339: " + err.Error())
		}
		nanos := t.UnixNano()
		if !time.Unix(0, nanos).Equal(t) {
			return nil, nil, problem.Invalid(arg.name + " exceeds the supported time range")
		}
		*arg.out = &nanos
	}
	if from != nil && to != nil && *from >= *to {
		return nil, nil, problem.Invalid("from must be earlier than to")
	}
	return from, to, nil
}

// parseTraceLogQuery 规范化主列表的筛选条件与显示方式。
func (s *Handler) parseTraceLogQuery(query url.Values) (tracing.LogQuery, error) {
	single := []string{"view", "from", "to", "date", "q", "trace_id", "span_id", "contains_category", "hide_idle_jobs", "limit", "cursor"}
	if err := allowedTraceParameters(query, single, []string{"source", "instance_id", "level", "root_category"}); err != nil {
		return tracing.LogQuery{}, err
	}
	filter := tracing.LogQuery{TraceView: true, Sources: canonicalStrings(query["source"]), Instances: canonicalStrings(query["instance_id"]), Keyword: strings.ToLower(strings.TrimSpace(query.Get("q")))}
	switch query.Get("view") {
	case "", "trace":
	case "raw":
		filter.TraceView = false
	default:
		return filter, problem.Invalid("view must be raw or trace")
	}

	switch query.Get("hide_idle_jobs") {
	case "", "false":
	case "true":
		filter.HideIdleJobs = true
	default:
		return filter, problem.Invalid("hide_idle_jobs must be true or false")
	}

	var err error
	filter.Page.Limit, err = s.pageLimit(query)
	if err != nil {
		return filter, err
	}
	filter.From, filter.To, err = traceTimeWindow(query)
	if err != nil {
		return filter, err
	}
	for _, arg := range []struct {
		name string
		out  *string
	}{{"trace_id", &filter.TraceID}, {"span_id", &filter.SpanID}} {
		if query.Has(arg.name) {
			*arg.out, err = input.TraceID(query.Get(arg.name))
			if err != nil {
				return filter, err
			}
		}
	}

	filter.RootCategories, filter.ContainsCategory = canonicalStrings(query["root_category"]), query.Get("contains_category")
	for _, category := range append([]string{filter.ContainsCategory}, filter.RootCategories...) {
		if strings.Trim(category, "abcdefghijklmnopqrstuvwxyz0123456789_.-") != "" {
			return filter, problem.Invalid("invalid span category")
		}
	}
	for _, name := range canonicalStrings(query["level"]) {
		level, err := logadmin.ParseLevel(name, false)
		if err != nil {
			return filter, err
		}
		filter.Levels = append(filter.Levels, level)
	}
	slices.Sort(filter.Levels)
	return filter, nil
}

// pageCursor 绑定游标到已规范化的参数和对应的排序键。
func pageCursor(raw, scope, order string, page *tracing.PageRequest) (*tracing.Watermark, error) {
	if raw == "" {
		return nil, nil
	}
	cursor, err := decodeTraceCursor(raw)
	if err != nil || cursor.Scope != scope || cursor.Anchor == nil {
		return nil, errTraceCursor
	}
	key := cursor.Anchor
	switch order {
	case "file":
		if _, err := time.Parse(logDateLayout, key.Day); err != nil || key.Volume < 0 || key.Offset < 0 || key.Time != 0 || key.ID != "" || key.Trace {
			return nil, errTraceCursor
		}
	case "display", "span":
		if key.Day != "" || key.Volume != 0 || key.Offset != 0 || key.ID == "" || order == "span" && key.Trace {
			return nil, errTraceCursor
		}
		if key.Trace || order == "span" {
			if normalized, err := input.TraceID(key.ID); err != nil || normalized != key.ID {
				return nil, errTraceCursor
			}
		}
	}
	page.Anchor, page.Previous = key, cursor.Previous
	return &cursor.Watermark, nil
}

// pageScope 编码规范化筛选或详情作用域，供游标比较。
func pageScope(prefix string, scope any) string {
	data, _ := json.Marshal(scope) // 范围使用本包定义的值类型。
	return fmt.Sprintf("%s:%s", prefix, data)
}
