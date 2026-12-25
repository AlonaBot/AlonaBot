package tracing

import (
	"cmp"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"strings"

	"github.com/AlonaBot/AlonaBot/internal/core/logging"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// LogQuery 选择主列表视图、成员证据与分页锚点。
type LogQuery struct {
	TraceView                                  bool
	From, To                                   *int64
	Sources, Instances, RootCategories         []string
	Levels                                     []slog.Level
	Keyword, TraceID, SpanID, ContainsCategory string
	HideIdleJobs                               bool // 只作用于 Trace 视图，见 activeTrace。
	Page                                       PageRequest
}

// LogCounts 分别统计匹配的 Trace 和原始日志。
type LogCounts struct {
	Logs        int64            `json:"logs"`
	Traces      int64            `json:"traces"`
	LogsByLevel map[string]int64 `json:"logs_by_level"`
}

// LogRow 可显示单条原始日志或一个 Trace 摘要。
type LogRow struct {
	Log   *LogRecord    `json:"log,omitempty"`
	Trace *TraceSummary `json:"trace,omitempty"`
}

var fileKeys = []string{"local_day", "volume", "offset"}

// timeFilter 应用包含起点、排除终点的时间窗。
func timeFilter(query *gorm.DB, name string, from, to *int64) *gorm.DB {
	if from != nil {
		query = query.Where(clause.Gte{Column: column(name), Value: *from})
	}
	if to != nil {
		query = query.Where(clause.Lt{Column: column(name), Value: *to})
	}
	return query
}

// levelFilter 将请求中的级别集合转换为匹配自定义级别的范围。
func levelFilter(levels []slog.Level) clause.Expression {
	conditions := make([]clause.Expression, 0, len(levels))
	for _, level := range levels {
		first := clause.Gte{Column: column("level"), Value: int(level)}
		last := clause.Lt{Column: column("level"), Value: int(level + 4)}
		switch level {
		case slog.LevelDebug:
			conditions = append(conditions, last)
		case logging.LevelCritical:
			conditions = append(conditions, first)
		default:
			conditions = append(conditions, clause.And(first, last))
		}
	}
	return clause.Or(conditions...)
}

// categories 依据快照内已采集的 Trace 和步骤判断类别。
func (s *Snapshot) categories(query *gorm.DB, f LogQuery) *gorm.DB {
	if len(f.RootCategories) > 0 {
		root := s.members(s.db.Table("traces"), "first_seq").Select("trace_id").Where(eq("traces.trace_id", column("log_locations.trace_id"))).Where(inStrings("root_category", f.RootCategories))
		query = query.Where(exists{query: root})
	}
	if f.ContainsCategory != "" {
		query = query.Where(s.hasCategory("log_locations.trace_id", f.ContainsCategory))
	}
	return query
}

// hasCategory 检查 Trace 在快照水位下是否有指定类别的步骤。
func (s *Snapshot) hasCategory(trace, category string) exists {
	query := s.members(s.db.Table("spans"), "first_seq").Select("trace_id").Where(eq("spans.trace_id", column(trace))).Where(eq("category", category))
	return exists{query: query}
}

// filterLogs 应用位置索引上的元数据筛选。
func (s *Snapshot) filterLogs(f LogQuery) *gorm.DB {
	query := timeFilter(s.members(s.positions(), "first_seq"), "logged_at", f.From, f.To)
	source := make([]clause.Expression, 0, 2)
	if len(f.Sources) > 0 {
		source = append(source, inStrings("source", f.Sources))
	}
	if len(f.Instances) > 0 {
		source = append(source, inStrings("instance_id", f.Instances))
	}
	if len(source) > 0 {
		query = query.Where(clause.Or(source...))
	}
	if len(f.Levels) > 0 {
		query = query.Where(levelFilter(f.Levels))
	}
	if f.TraceID != "" {
		query = query.Where(eq("trace_id", f.TraceID))
	}
	if f.SpanID != "" {
		query = query.Where(eq("span_id", f.SpanID))
	}
	return s.categories(query, f)
}

// filterTraces 匹配 Trace 固定入口，以及同一条关联日志上的条件。
func (s *Snapshot) filterTraces(f LogQuery) *gorm.DB {
	query := timeFilter(s.members(s.db.Table("traces"), "first_seq"), "started_at", f.From, f.To)
	if f.TraceID != "" {
		query = query.Where(eq("trace_id", f.TraceID))
	}
	if len(f.RootCategories) > 0 {
		query = query.Where(inStrings("root_category", f.RootCategories))
	}
	if f.ContainsCategory != "" {
		query = query.Where(s.hasCategory("traces.trace_id", f.ContainsCategory))
	}
	if f.HideIdleJobs {
		query = query.Where(s.activeTrace())
	}
	if f.SpanID != "" {
		span := s.members(s.db.Table("spans"), "first_seq").Select("span_id").Where(eq("spans.trace_id", column("traces.trace_id"))).Where(eq("span_id", f.SpanID))
		query = query.Where(exists{query: span})
	}
	if f.Keyword == "" && (len(f.Levels) > 0 || len(f.Sources) > 0 || len(f.Instances) > 0) {
		related := f
		related.TraceID, related.RootCategories, related.ContainsCategory = "", nil, ""
		logs := s.filterLogs(related).Select("trace_id").Where(eq("log_locations.trace_id", column("traces.trace_id")))
		var match clause.Expression = exists{query: logs}
		if len(f.Levels) == 0 && len(f.Sources) > 0 {
			match = clause.Or(inStrings("source", f.Sources), match)
		}
		query = query.Where(match)
	}
	return query
}

// activeTrace 排除空跑的周期作业：没有失败，没写日志，处理器内也没有调用任何步骤。
func (s *Snapshot) activeTrace() clause.Expression {
	steps := s.db.Table("spans").Select("span_id").Where(eq("spans.trace_id", column("traces.trace_id"))).
		Where(clause.Neq{Column: column("parent_span_id"), Value: column("traces.root_span_id")})
	logs := s.positions().Select("record_id").Where(eq("log_locations.trace_id", column("traces.trace_id")))
	return clause.Or(
		clause.Neq{Column: column("event_type"), Value: scheduledEvent},
		clause.Not(clause.Like{Column: column("title"), Value: recurringJobPrefix + "%"}),
		clause.Not(inStrings("status", []string{string(Running), string(Succeeded)})),
		exists{query: steps}, exists{query: logs},
	)
}

// countLogs 从同一快照计算不跨级别重复的日志数。
func (s *Snapshot) countLogs(f LogQuery) (*LogCounts, error) {
	result := &LogCounts{LogsByLevel: levelCounts()}
	var levels []struct {
		Level int
		Count int64
	}
	if err := s.filterLogs(f).Select("level,count(*) AS count").Group("level").Find(&levels).Error; err != nil {
		return nil, err
	}
	for _, level := range levels {
		result.Logs += level.Count
		result.LogsByLevel[levelBucket(level.Level)] += level.Count
	}
	return result, s.filterTraces(f).Count(&result.Traces).Error
}

// fileOrder 应用物理日志位置的键集顺序。
func fileOrder(query *gorm.DB, page PageRequest) *gorm.DB {
	older := !page.Previous
	if key := page.Anchor; key != nil {
		query = query.Where(tupleRange{keys: fileKeys, values: []any{key.Day, key.Volume, key.Offset}, older: older})
	}
	return ordered(query, older, fileKeys...)
}

// logKey 返回历史日志的物理追加位置。
func logKey(row locationRow) Key {
	return Key{Day: row.LocalDay, Volume: row.Volume, Offset: row.Offset}
}

// compareDisplay 比较混排列表的起始时间、分支和身份。
func compareDisplay(a, b Key) int {
	if a.Time != b.Time {
		return cmp.Compare(a.Time, b.Time)
	}
	if a.Trace != b.Trace {
		if a.Trace {
			return 1
		}
		return -1
	}
	return strings.Compare(a.ID, b.ID)
}

// displayOrder 让两个混排分支各自使用有序索引。
func displayOrder(query *gorm.DB, page PageRequest, trace bool, stamp, id string) *gorm.DB {
	older := !page.Previous
	if key := page.Anchor; key != nil {
		anchor := clause.Lt{Column: column(stamp), Value: key.Time}
		switch {
		case key.Trace == trace:
			query = query.Where(tupleRange{keys: []string{stamp, id}, values: []any{key.Time, key.ID}, older: older})
		case older && !trace:
			query = query.Where(clause.Lte(anchor))
		case older:
			query = query.Where(anchor)
		case trace:
			query = query.Where(clause.Gte(anchor))
		default:
			query = query.Where(clause.Gt(anchor))
		}
	}
	return ordered(query, older, stamp, id)
}

type standaloneFrom struct{}

// Name 按固定部分索引读取普通日志。
func (standaloneFrom) Name() string { return "FROM" }

// Build 生成固定的普通日志索引选择，避免同一分支临时排序。
func (standaloneFrom) Build(b clause.Builder) {
	b.WriteQuoted(clause.Table{Name: "log_locations"})
	_, _ = b.WriteString(" INDEXED BY ")
	b.WriteQuoted(column("locations_standalone"))
}

// MergeClause 替换普通日志分支的 FROM 表达式。
func (f standaloneFrom) MergeClause(c *clause.Clause) { c.Expression = f }

// scanLocations 逐行读取窄位置投影，允许页面在填满后停止。
func scanLocations(query *gorm.DB, visit func(locationRow) (bool, error)) (result error) {
	rows, err := query.Select("record_id", "file_id", "local_day", "volume", "offset", "length", "logged_at", "source", "level", "trace_id", "span_id", "last_seq").Rows()
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, rows.Close()) }()

	for rows.Next() {
		var row locationRow
		if err := rows.Scan(&row.RecordID, &row.FileID, &row.LocalDay, &row.Volume, &row.Offset, &row.Length, &row.LoggedAt, &row.Source, &row.Level, &row.TraceID, &row.SpanID, &row.LastSeq); err != nil {
			return err
		}
		more, err := visit(row)
		if err != nil || !more {
			return err
		}
	}
	return rows.Err()
}

// logPage 填满候选页，轮转删除的文件在读位置时跳过。
func (s *Snapshot) logPage(query *gorm.DB, page PageRequest, display bool, subtree map[string]bool) ([]keyed[LogRow], error) {
	rows := make([]keyed[LogRow], 0, page.Limit+1)
	err := scanLocations(query, func(position locationRow) (bool, error) {
		if subtree != nil && (position.SpanID == nil || !subtree[*position.SpanID]) {
			return true, nil
		}
		log, err := s.logRecord(position)
		if err != nil {
			return false, err
		}
		if log != nil {
			key := logKey(position)
			if display {
				key = Key{Time: position.LoggedAt, ID: position.RecordID}
			}
			rows = append(rows, keyed[LogRow]{key: key, value: LogRow{Log: log}})
		}
		return len(rows) <= page.Limit, nil
	})
	return rows, err
}

// sortDisplay 按查询方向恢复两个有序分支的共同边界。
func sortDisplay(rows []keyed[LogRow], previous bool) {
	slices.SortFunc(rows, func(a, b keyed[LogRow]) int {
		order := compareDisplay(a.key, b.key)
		if previous {
			return order
		}
		return -order
	})
}

// LogPage 读取主列表和首屏精确计数。
func (s *Snapshot) LogPage(f LogQuery) (Page[LogRow], *LogCounts, error) {
	if err := s.checkFiles(); err != nil {
		return Page[LogRow]{}, nil, err
	}
	if f.Keyword != "" {
		return s.keywordPage(f)
	}

	var counts *LogCounts
	if f.Page.Anchor == nil {
		var err error
		counts, err = s.countLogs(f)
		if err != nil {
			return Page[LogRow]{}, nil, err
		}
	}
	logs := s.filterLogs(f)
	if !f.TraceView {
		rows, err := s.logPage(fileOrder(logs, f.Page), f.Page, false, nil)
		return pageFrom(rows, f.Page), counts, err
	}

	standalone := logs.Clauses(standaloneFrom{}).Where(eq("trace_id", nil))
	rows, err := s.logPage(displayOrder(standalone, f.Page, false, "logged_at", "record_id"), f.Page, true, nil)
	if err != nil {
		return Page[LogRow]{}, nil, err
	}
	var traces []traceRow
	if err := displayOrder(s.filterTraces(f), f.Page, true, "started_at", "trace_id").Limit(f.Page.Limit + 1).Find(&traces).Error; err != nil {
		return Page[LogRow]{}, nil, err
	}
	out, err := s.mergeDisplay(rows, traces, f.Page)
	return out, counts, err
}

// mergeDisplay 合并物理日志和 Trace，按当前页批量读取摘要。
func (s *Snapshot) mergeDisplay(logs []keyed[LogRow], traces []traceRow, page PageRequest) (Page[LogRow], error) {
	byID := make(map[string]traceRow, len(traces))
	for _, row := range traces {
		byID[row.TraceID] = row
		logs = append(logs, keyed[LogRow]{key: Key{Time: row.StartedAt, ID: row.TraceID, Trace: true}})
	}
	sortDisplay(logs, page.Previous)
	logs = logs[:min(len(logs), page.Limit+1)]

	var visible []traceRow
	for _, row := range logs[:min(len(logs), page.Limit)] {
		if row.key.Trace {
			visible = append(visible, byID[row.key.ID])
		}
	}
	summaries, err := s.summaries(visible)
	if err != nil {
		return Page[LogRow]{}, err
	}
	for i := range logs {
		if logs[i].key.Trace {
			logs[i].value.Trace = summaries[logs[i].key.ID]
		}
	}
	return pageFrom(logs, page), nil
}

// withinDisplay 检查混排候选是否严格位于请求的锚点一侧。
func withinDisplay(key Key, page PageRequest) bool {
	if page.Anchor == nil {
		return true
	}
	relative := compareDisplay(key, *page.Anchor)
	if page.Previous {
		return relative > 0
	}
	return relative < 0
}

// keywordPage 对缩小后的候选逐行读取正文，首屏保留准确计数。
func (s *Snapshot) keywordPage(f LogQuery) (Page[LogRow], *LogCounts, error) {
	first := f.Page.Anchor == nil
	var counts *LogCounts
	if first {
		counts = &LogCounts{LogsByLevel: levelCounts()}
	}
	matchingTraces := make(map[string]bool)
	picked := make([]keyed[LogRow], 0, f.Page.Limit+1)
	query := s.filterLogs(f)
	if f.TraceView || first {
		query = ordered(query, true, fileKeys...)
	} else {
		query = fileOrder(query, f.Page)
	}

	err := scanLocations(query, func(position locationRow) (bool, error) {
		body, err := s.logBody(position)
		if err != nil || body == nil {
			return err == nil, err
		}
		match, err := logging.MatchIndexedRecord(body, position.LocalDay, f.Keyword)
		match = match || position.TraceID != nil && strings.Contains(*position.TraceID, f.Keyword)
		if err != nil || !match {
			return err == nil, err
		}
		if counts != nil {
			counts.Logs++
			counts.LogsByLevel[levelBucket(position.Level)]++
		}
		if position.TraceID != nil {
			matchingTraces[*position.TraceID] = true
		}

		if !f.TraceView {
			if len(picked) <= f.Page.Limit {
				log, err := indexedLog(position, body)
				if err != nil {
					return false, err
				}
				picked = append(picked, keyed[LogRow]{key: logKey(position), value: LogRow{Log: log}})
			}
			return first || len(picked) <= f.Page.Limit, nil
		}
		key := Key{Time: position.LoggedAt, ID: position.RecordID}
		if position.TraceID == nil && withinDisplay(key, f.Page) {
			log, err := indexedLog(position, body)
			if err != nil {
				return false, err
			}
			picked = append(picked, keyed[LogRow]{key: key, value: LogRow{Log: log}})
			// 分段归并避免保留全量普通日志正文。
			if len(picked) == 2*(f.Page.Limit+1) {
				sortDisplay(picked, f.Page.Previous)
				clear(picked[f.Page.Limit+1:])
				picked = picked[:f.Page.Limit+1]
			}
		}
		return true, nil
	})
	if err != nil {
		return Page[LogRow]{}, nil, err
	}
	if !first && !f.TraceView {
		return pageFrom(picked, f.Page), nil, nil
	}

	traces, total, err := s.keywordTraces(f, matchingTraces, first)
	if err != nil {
		return Page[LogRow]{}, nil, err
	}
	if counts != nil {
		counts.Traces = total
	}
	if !f.TraceView {
		return pageFrom(picked, f.Page), counts, nil
	}
	sortDisplay(picked, f.Page.Previous)
	out, err := s.mergeDisplay(picked[:min(len(picked), f.Page.Limit+1)], traces, f.Page)
	return out, counts, err
}

// keywordTraces 匹配关联日志、调用入口、步骤和执行记录。
func (s *Snapshot) keywordTraces(f LogQuery, logs map[string]bool, full bool) (result []traceRow, count int64, failure error) {
	query := s.filterTraces(f)
	if full {
		query = ordered(query, true, "started_at", "trace_id")
	} else {
		query = displayOrder(query, f.Page, true, "started_at", "trace_id")
	}

	stepText := make(map[string]bool)
	searchText := len(f.Levels) == 0 && (len(f.Sources) > 0 || len(f.Instances) == 0)
	if searchText {
		scan := s.members(s.db.Table("spans"), "first_seq").Where(clause.Neq{Column: column("trace_id"), Value: nil})
		if f.SpanID != "" {
			scan = scan.Where(eq("span_id", f.SpanID))
		}
		if f.TraceID != "" {
			scan = scan.Where(eq("trace_id", f.TraceID))
		}
		rows, err := scan.Select("trace_id", "category", "operation", "name").Rows()
		if err != nil {
			return nil, 0, err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var id, category, operation, name string
			if err := rows.Scan(&id, &category, &operation, &name); err != nil {
				return nil, 0, err
			}
			if containsKeyword(f.Keyword, category, operation, name) {
				stepText[id] = true
			}
		}
		if err := rows.Err(); err != nil {
			return nil, 0, err
		}
		if err := rows.Close(); err != nil {
			return nil, 0, err
		}

		// 执行记录归属整个调用，按入口时间和 Trace ID 排序后，同一调用的命中行连续出现。
		query = withExecutionText(query)
	}
	rows, err := query.Rows()
	if err != nil {
		return nil, 0, err
	}
	defer func() { failure = errors.Join(failure, rows.Close()) }()
	var total int64
	matches := make([]traceRow, 0, f.Page.Limit+1)
	var matchedID string
	for rows.Next() {
		var hit traceSearchRow
		if err := s.db.ScanRows(rows, &hit); err != nil {
			return nil, 0, err
		}
		row := hit.Trace
		if row.TraceID == matchedID {
			continue
		}
		canMatchText := len(f.Levels) == 0 && ((len(f.Sources) == 0 && len(f.Instances) == 0) || slices.Contains(f.Sources, row.Source))
		matchesText := canMatchText && (stepText[row.TraceID] || hit.matches(f.Keyword))
		if !logs[row.TraceID] && !matchesText {
			continue
		}
		matchedID = row.TraceID
		total++
		if len(matches) <= f.Page.Limit {
			matches = append(matches, row)
		}
		if !full && len(matches) > f.Page.Limit {
			break
		}
	}
	return matches, total, rows.Err()
}

// traceSearchRow 只读取列表和步骤使用的执行字段，跳过媒体预览。
type traceSearchRow struct {
	Trace                                    traceRow `gorm:"embedded"`
	Stage, Name, Model, TargetModel, Context string
}

// withExecutionText 按调用索引关联执行记录，保留没有执行记录的调用和原有排序。
func withExecutionText(query *gorm.DB) *gorm.DB {
	return query.Joins(`LEFT JOIN (SELECT trace_id AS execution_trace_id, detail, body FROM executions)
 ON execution_trace_id = traces.trace_id`).Select(`traces.*,
 json_extract(detail, '$.stage') AS stage, json_extract(detail, '$.name') AS name,
 json_extract(detail, '$.attempt.model') AS model, json_extract(detail, '$.attempt.target_model') AS target_model,
 json_extract(body, '$.context') AS context`)
}

// matches 与列表一样，从每份结构化上下文末尾取最近的用户消息。纯文本提示没有消息列表。
func (r traceSearchRow) matches(keyword string) bool {
	if containsKeyword(keyword, r.Trace.Title, r.Trace.TraceID, r.Stage, r.Name, r.Model, r.TargetModel) {
		return true
	}
	var context struct {
		Messages []struct {
			Role string
			Text *string
		}
	}
	if r.Context == "" || json.Unmarshal([]byte(r.Context), &context) != nil {
		return false
	}
	for i := len(context.Messages) - 1; i >= 0; i-- {
		message := context.Messages[i]
		if message.Role == "user" && message.Text != nil {
			return containsKeyword(keyword, *message.Text)
		}
	}
	return false
}

// containsKeyword 按已转为小写的字面子串匹配各字段。
func containsKeyword(keyword string, fields ...string) bool {
	for _, field := range fields {
		if strings.Contains(strings.ToLower(field), keyword) {
			return true
		}
	}
	return false
}
