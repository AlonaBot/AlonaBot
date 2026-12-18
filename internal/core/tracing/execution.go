package tracing

import (
	"context"
	"errors"
	"reflect"

	"github.com/AlonaBot/AlonaBot/contracts/execution"
	"gorm.io/gorm/clause"
)

// executionRow 将元数据、正文和媒体分列，允许分别到期。
type executionRow struct {
	ID, TraceID string
	StartedAtMS int64            `gorm:"column:started_at_ms"`
	Detail      execution.Report `gorm:"serializer:json"`
	Body        *execution.Body  `gorm:"serializer:json"`
	Preview     string
}

// ErrExecutionConflict 表示同一事件 ID 已用于不同的执行事件。
var ErrExecutionConflict = errors.New("execution event ID conflicts with an existing event")

// RecordExecution 同步保存过滤后的事件；重发时元数据须与首次一致，正文可因采集开关不同，保留首次内容。
func (s *Store) RecordExecution(ctx context.Context, trace string, report execution.Report) error {
	row := executionRow{ID: report.ID, TraceID: trace, StartedAtMS: report.StartedAtMS, Body: report.Body, Preview: report.Preview}
	report.Body, report.Preview = nil, ""
	row.Detail = report
	db := s.db.WithContext(ctx).Table("executions")
	result := db.Clauses(clause.OnConflict{DoNothing: true}).Create(&row)
	if result.Error != nil || result.RowsAffected != 0 {
		return result.Error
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
		reports[i].Preview = row.Preview
	}
	return reports, nil
}
