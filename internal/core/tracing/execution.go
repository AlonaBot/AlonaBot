package tracing

import (
	"context"
	"errors"
	"reflect"
	"time"

	"github.com/AlonaBot/AlonaBot/contracts/execution"
	"gorm.io/gorm/clause"
)

// executionRow 将元数据、正文和媒体分列，允许分别到期。
type executionRow struct {
	ID, TraceID string
	StartedAtMS int64            `gorm:"column:started_at_ms"`
	Detail      execution.Report `gorm:"serializer:json"`
	Body        *execution.Body  `gorm:"serializer:json"`
	Preview     *string
}

// Retention 指定执行信息、正文和媒体预览各自的保留天数。
type Retention struct{ Execution, Body, Preview int }

// ErrExecutionConflict 表示同一事件 ID 已用于不同的执行事件。
var ErrExecutionConflict = errors.New("execution event ID conflicts with an existing event")

// RecordExecution 同步保存过滤后的事件；重发时元数据须与首次一致，正文可因采集开关不同，保留首次内容。
func (s *Store) RecordExecution(ctx context.Context, trace string, report execution.Report) error {
	row := executionRow{ID: report.ID, TraceID: trace, StartedAtMS: report.StartedAtMS, Body: report.Body}
	if preview := report.Preview; preview != "" {
		row.Preview = &preview
	}
	report.Body, report.Preview = nil, ""
	row.Detail = report
	db := s.db.WithContext(ctx).Table("executions")
	result := db.Clauses(clause.OnConflict{DoNothing: true}).Create(&row)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 0 {
		s.Wake()
		return nil
	}
	var existing executionRow
	if err := db.Where(eq("id", row.ID)).Take(&existing).Error; err != nil {
		return err
	}
	if existing.TraceID != trace || !reflect.DeepEqual(existing.Detail, report) {
		return ErrExecutionConflict
	}
	return nil
}

// Executions 按发生时间及同毫秒内的写入顺序返回本次追踪的事件。
func (s *Store) Executions(ctx context.Context, trace string) ([]execution.Report, error) {
	var rows []executionRow
	if err := ordered(s.reader.WithContext(ctx).Table("executions").Where(eq("trace_id", trace)), false, "started_at_ms", "rowid").Find(&rows).Error; err != nil {
		return nil, err
	}
	reports := make([]execution.Report, len(rows))
	for i, row := range rows {
		reports[i] = row.Detail
		reports[i].Body = row.Body
		if row.Preview != nil {
			reports[i].Preview = *row.Preview
		}
	}
	return reports, nil
}

// RunTraces 返回各轮次执行事件所属的追踪编号，since 为这些轮次中最早的开始时间（毫秒）；没有事件的轮次不在结果中。
func (s *Store) RunTraces(ctx context.Context, runs []string, since int64) (map[string]string, error) {
	var rows []struct{ RunID, TraceID string }
	err := s.reader.WithContext(ctx).Table("executions").Distinct("detail->>'run_id' AS run_id", "trace_id").
		Where("started_at_ms >= ? AND detail->>'run_id' IN ?", since, runs).Find(&rows).Error
	if err != nil {
		return nil, err
	}
	traces := make(map[string]string, len(rows))
	for _, row := range rows {
		traces[row.RunID] = row.TraceID
	}
	return traces, nil
}

// expireExecutions 分批清理到期记录和内容；满批时交还写入协程，下一轮继续。
func (s *Store) expireExecutions(now time.Time) (bool, error) {
	// 用当地日期计算日历天数，先排除早于 Unix 纪元的保留边界，避免超大天数参与日期运算。
	const secondsPerDay = int64(24 * time.Hour / time.Second)
	year, month, day := now.Date()
	daysSinceEpoch := time.Date(year, month, day, 0, 0, 0, 0, time.UTC).Unix() / secondsPerDay
	for _, expired := range []struct {
		statement string
		days      int
	}{
		{`DELETE FROM executions WHERE rowid IN (
			SELECT rowid FROM executions WHERE started_at_ms < ? ORDER BY started_at_ms LIMIT ?)`, s.retention.Execution},
		{`UPDATE executions SET body = NULL WHERE rowid IN (
			SELECT rowid FROM executions INDEXED BY executions_body WHERE body IS NOT NULL AND started_at_ms < ? ORDER BY started_at_ms LIMIT ?)`, s.retention.Body},
		{`UPDATE executions SET preview = NULL WHERE rowid IN (
			SELECT rowid FROM executions INDEXED BY executions_preview WHERE preview IS NOT NULL AND started_at_ms < ? ORDER BY started_at_ms LIMIT ?)`, s.retention.Preview},
	} {
		if int64(expired.days) > daysSinceEpoch {
			continue
		}
		cutoff := time.Date(year, month, day-expired.days, 0, 0, 0, 0, now.Location())
		if !cutoff.Before(now) || cutoff.UnixMilli() <= 0 {
			continue
		}
		result := s.db.Exec(expired.statement, cutoff.UnixMilli(), batchCapacity)
		if result.Error != nil {
			return false, result.Error
		}
		if result.RowsAffected == batchCapacity {
			return true, nil
		}
	}
	return false, nil
}

// trimExecutions 优先释放最旧一批正文和预览，下一轮重算预算后再决定是否删除元数据。
func (s *Store) trimExecutions() (content, removed bool, err error) {
	cleared := s.db.Exec(`UPDATE executions SET body = NULL, preview = NULL WHERE rowid IN (
			SELECT rowid FROM executions INDEXED BY executions_content WHERE body IS NOT NULL OR preview IS NOT NULL ORDER BY started_at_ms LIMIT ?)`, batchCapacity)
	if cleared.Error != nil || cleared.RowsAffected > 0 {
		return cleared.RowsAffected > 0, false, cleared.Error
	}
	deleted := s.db.Exec(`DELETE FROM executions WHERE rowid IN (SELECT rowid FROM executions ORDER BY started_at_ms LIMIT ?)`, batchCapacity)
	return false, deleted.RowsAffected > 0, deleted.Error
}
