package tracing

import (
	"errors"
	"log/slog"
	"strings"
	"time"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/logging"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// LogRecord 保留原始日志、展示的 Trace 编号和索引中的步骤关联。
type LogRecord struct {
	RecordID string         `json:"record_id"`
	Seq      int64          `json:"seq,string"`
	Time     time.Time      `json:"time"`
	Level    string         `json:"level"`
	Source   string         `json:"source"`
	Message  string         `json:"message"`
	Attrs    map[string]any `json:"attrs"`
	TraceID  *string        `json:"trace_id"`
	SpanID   *string        `json:"span_id"`
}

// TraceSummary 表示列表和实时更新中的完整保留摘要。
type TraceSummary struct {
	TraceID        string           `json:"trace_id"`
	RootSpanID     *string          `json:"root_span_id"`
	RootCategory   *string          `json:"root_category"`
	Title          string           `json:"title"`
	Source         string           `json:"source"`
	StartedAt      time.Time        `json:"started_at"`
	EndedAt        *time.Time       `json:"ended_at"`
	Status         *string          `json:"status"`
	Categories     []Category       `json:"categories"`
	SpanCount      int64            `json:"span_count"`
	LogCount       int64            `json:"log_count"`
	LogsByLevel    map[string]int64 `json:"logs_by_level"`
	PartialExpired bool             `json:"partial_expired"`
	Incomplete     bool             `json:"incomplete"`
	Idle           bool             `json:"idle"` // 空跑的周期作业，规则见 activeTrace。
	Seq            int64            `json:"seq,string"`
}

// SpanSummary 暴露步骤的保留时间线、结果与受控属性。
type SpanSummary struct {
	SpanID       string         `json:"span_id"`
	TraceID      *string        `json:"trace_id"`
	ParentSpanID *string        `json:"parent_span_id"`
	Category     Category       `json:"category"`
	Operation    string         `json:"operation"`
	Name         string         `json:"name"`
	Source       string         `json:"source"`
	Target       *string        `json:"target"`
	StartedAt    time.Time      `json:"started_at"`
	ObservedAt   time.Time      `json:"observed_at"`
	EndedAt      *time.Time     `json:"ended_at"`
	Status       Status         `json:"status"`
	Reason       *string        `json:"reason"`
	ErrorCode    *string        `json:"error_code"`
	Partial      bool           `json:"partial"`
	Attributes   map[string]any `json:"attributes"`
	ChildCount   int64          `json:"child_count"`
	Seq          int64          `json:"seq,string"`
}

// CaptureGap 界定一个已知缺口，未知数量保持空值。
type CaptureGap struct {
	Reason  string    `json:"reason"`
	From    time.Time `json:"from"`
	To      time.Time `json:"to"`
	Count   *uint64   `json:"count"`
	Scope   string    `json:"scope"`
	TraceID *string   `json:"trace_id,omitempty"`
}

// Coverage 描述 Trace 中可读取步骤的覆盖情况。
type Coverage struct {
	Spans string `json:"spans"`
}

// TraceDetail 包含摘要、根步骤和完整性证据。
type TraceDetail struct {
	Trace      *TraceSummary `json:"trace"`
	RootSpan   *SpanSummary  `json:"root_span"`
	EventID    *string       `json:"event_id"`
	EventType  *string       `json:"event_type"`
	ObservedAt time.Time     `json:"observed_at"`
	Reason     *string       `json:"reason"`
	Coverage   Coverage      `json:"coverage"`
	Gaps       []CaptureGap  `json:"gaps"`
}

// recordedTime 以 UTC 展示已知的持久化纳秒时间。
func recordedTime(value int64) time.Time { return time.Unix(0, value).UTC() }

// recordedEnd 保留未观察到终态时间的空值。
func recordedEnd(value *int64) *time.Time {
	if value == nil {
		return nil
	}
	t := recordedTime(*value)
	return &t
}

// recordLevel 保留原始日志的级别拼写。
func recordLevel(level slog.Level) string {
	if level == logging.LevelCritical {
		return "CRITICAL"
	}
	return level.String()
}

// levelCounts 初始化五种展示级别的计数。
func levelCounts() map[string]int64 {
	return map[string]int64{"debug": 0, "info": 0, "warn": 0, "error": 0, "critical": 0}
}

// levelBucket 将自定义级别归入相邻标准级别。
func levelBucket(level int) string {
	switch {
	case level >= int(logging.LevelCritical):
		return "critical"
	case level >= int(slog.LevelError):
		return "error"
	case level >= int(slog.LevelWarn):
		return "warn"
	case level >= int(slog.LevelInfo):
		return "info"
	default:
		return "debug"
	}
}

// summaries 汇总当前完整保留范围，与页面的筛选和旧水位独立。
func (s *Snapshot) summaries(rows []traceRow) (map[string]*TraceSummary, error) {
	result := make(map[string]*TraceSummary, len(rows))
	if len(rows) == 0 {
		return result, nil
	}
	if err := s.checkFiles(); err != nil {
		return nil, err
	}

	ids := make([]string, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.TraceID)
		result[row.TraceID] = &TraceSummary{TraceID: row.TraceID, RootSpanID: row.RootSpanID, RootCategory: textPointer(string(row.RootCategory)), Title: row.Title, Source: row.Source,
			StartedAt: recordedTime(row.StartedAt), EndedAt: recordedEnd(row.EndedAt), Status: textPointer(string(row.Status)), Categories: []Category{}, LogsByLevel: levelCounts(), PartialExpired: row.Expired, Incomplete: row.Incomplete, Idle: true, Seq: row.LastSeq}
	}

	var active []string
	if err := s.db.Table("traces").Where(inStrings("trace_id", ids)).Where(s.activeTrace()).Pluck("trace_id", &active).Error; err != nil {
		return nil, err
	}
	for _, id := range active {
		result[id].Idle = false
	}

	var categories []struct {
		TraceID  string
		Category Category
		Count    int64
	}
	if err := s.db.Table("spans").Where(inStrings("trace_id", ids)).Select("trace_id, category, count(*) AS count").Group("trace_id, category").Find(&categories).Error; err != nil {
		return nil, err
	}
	for _, row := range categories {
		entry := result[row.TraceID]
		entry.Categories = append(entry.Categories, row.Category)
		entry.SpanCount += row.Count
	}

	var logs []struct {
		TraceID string
		Level   int
		Count   int64
	}
	if err := s.positions().Where(inStrings("trace_id", ids)).Select("trace_id, level, count(*) AS count").Group("trace_id, level").Find(&logs).Error; err != nil {
		return nil, err
	}
	for _, row := range logs {
		entry := result[row.TraceID]
		entry.LogCount += row.Count
		entry.LogsByLevel[levelBucket(row.Level)] += row.Count
	}
	return result, nil
}

// spanSummaries 读取保留子节点数量并转换已存的步骤元数据。
func (s *Snapshot) spanSummaries(rows []spanRow) ([]SpanSummary, error) {
	result := make([]SpanSummary, 0, len(rows))
	if len(rows) == 0 {
		return result, nil
	}
	ids := make([]string, 0, len(rows))
	traces := make([]string, 0, len(rows))
	unassociated := false
	for _, row := range rows {
		ids = append(ids, row.SpanID)
		if row.TraceID == nil {
			unassociated = true
		} else {
			traces = append(traces, *row.TraceID)
		}
	}
	scope := clause.Expression(inStrings("trace_id", traces))
	if unassociated {
		scope = clause.Or(scope, eq("trace_id", nil))
	}
	var children []struct {
		ParentSpanID string
		Count        int64
	}
	if err := s.db.Table("spans").Where(scope).Where(inStrings("parent_span_id", ids)).Select("parent_span_id,count(*) AS count").Group("parent_span_id").Find(&children).Error; err != nil {
		return nil, err
	}
	counts := make(map[string]int64, len(children))
	for _, child := range children {
		counts[child.ParentSpanID] = child.Count
	}

	for _, row := range rows {
		span := SpanSummary{SpanID: row.SpanID, TraceID: row.TraceID, ParentSpanID: row.ParentSpanID, Category: row.Category, Operation: row.Operation, Name: row.Name, Source: row.Source, Target: textPointer(row.Target),
			StartedAt: recordedTime(row.StartedAt), ObservedAt: recordedTime(row.ObservedAt), EndedAt: recordedEnd(row.EndedAt), Status: row.Status, Reason: textPointer(row.Reason), Partial: row.Partial, Seq: row.LastSeq, ChildCount: counts[row.SpanID]}
		if row.ErrorCode != 0 {
			span.ErrorCode = textPointer(strings.TrimPrefix(pb.ErrorCode(row.ErrorCode).String(), "ERROR_CODE_"))
		}
		span.Attributes = stepAttributes(row)
		result = append(result, span)
	}
	return result, nil
}

// stepAttributes 将 Core 采集的阶段、回执和计数转换为步骤属性。
func stepAttributes(row spanRow) map[string]any {
	attrs := make(map[string]any)
	if row.Phase != "" {
		attrs["phase"] = row.Phase
	}
	if row.MatchedEventID != "" {
		attrs["matched_event_id"] = row.MatchedEventID
	}
	if row.AckCount != 0 {
		attrs["ack_count"] = row.AckCount
	}
	if row.Receipt != 0 {
		attrs["receipt"] = strings.ToLower(strings.TrimPrefix(pb.SendStatus(row.Receipt).String(), "SEND_STATUS_"))
		attrs["accepted"], attrs["rejected"] = row.Accepted, row.Rejected
		attrs["unknown"], attrs["not_attempted"] = row.Unknown, row.NotAttempted
	}
	return attrs
}

// captureGap 映射缺口范围和明确归属。
func captureGap(row gapRow) CaptureGap {
	scope := "global"
	if row.TraceID != nil {
		scope = "trace"
	}
	return CaptureGap{Reason: row.Reason, From: recordedTime(row.FromTime), To: recordedTime(row.ToTime), Count: row.Count, Scope: scope, TraceID: row.TraceID}
}

// traceRow 按主键读取当前作用域的保留 Trace。
func (s *Snapshot) traceRow(id string) (traceRow, error) {
	var row traceRow
	err := s.members(s.db.Table("traces"), "first_seq").Where(eq("trace_id", id)).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return row, ErrTraceNotFound
	}
	return row, err
}

// spanRow 按 ID 和 Trace 归属定位一个已保留的步骤。
func (s *Snapshot) spanRow(trace, id string) (spanRow, error) {
	var row spanRow
	err := s.members(s.db.Table("spans"), "first_seq").Where(eq("span_id", id)).Where(eq("trace_id", trace)).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return row, ErrSpanNotFound
	}
	return row, err
}

// Detail 读取根步骤和当前完整保留摘要。
func (s *Snapshot) Detail(id string) (TraceDetail, error) {
	row, err := s.traceRow(id)
	if err != nil {
		return TraceDetail{}, err
	}
	summaries, err := s.summaries([]traceRow{row})
	if err != nil {
		return TraceDetail{}, err
	}
	detail := TraceDetail{Trace: summaries[id], EventID: textPointer(row.EventID), EventType: textPointer(row.EventType), ObservedAt: recordedTime(row.ObservedAt), Reason: textPointer(row.Reason),
		Coverage: Coverage{Spans: "observed"}, Gaps: []CaptureGap{}}

	if row.RootSpanID == nil {
		detail.Coverage.Spans = "logs_only"
	} else {
		root, err := s.spanRow(id, *row.RootSpanID)
		switch {
		case errors.Is(err, ErrSpanNotFound):
		case err != nil:
			return TraceDetail{}, err
		default:
			spans, err := s.spanSummaries([]spanRow{root})
			if err != nil {
				return TraceDetail{}, err
			}
			detail.RootSpan = &spans[0]
		}
	}

	var gaps []gapRow
	if err := ordered(s.traceGaps(row), false, "first_seq").Find(&gaps).Error; err != nil {
		return TraceDetail{}, err
	}
	for _, gap := range gaps {
		detail.Gaps = append(detail.Gaps, captureGap(gap))
	}
	return detail, nil
}

// TraceStatus 只报告目标 Trace 的持久缺口及与观测窗口相交的全局缺口。
func (s *Snapshot) TraceStatus(id string) (CaptureStatus, error) {
	status := s.captureStatus()
	row, err := s.traceRow(id)
	if err != nil {
		return status, err
	}
	return gapStatus(status, s.traceGaps(row))
}

// traceGaps 让详情缺口列表与详情和步骤端点的采集状态共享同一范围。
func (s *Snapshot) traceGaps(row traceRow) *gorm.DB {
	global := clause.And(eq("trace_id", nil), clause.Lte{Column: column("from_time"), Value: row.ObservedAt}, clause.Gte{Column: column("to_time"), Value: row.StartedAt})
	return s.db.Table("capture_gaps").Where(clause.Or(eq("trace_id", row.TraceID), global))
}
