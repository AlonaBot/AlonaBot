package tracing

import (
	"cmp"
	"slices"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Update 保存已提交实体的一个版本或一条缺口。
type Update struct {
	Seq   int64
	Log   *LogRecord
	Trace *TraceSummary
	Span  *SpanSummary
	Gap   *CaptureGap
}

type updateRow struct {
	seq   int64
	log   *locationRow
	trace *traceRow
	span  *spanRow
	gap   *gapRow
}

// Updates 在当前位置之后归并一批更新，并返回下一次查找的水位。
func (s *Snapshot) Updates(after int64) ([]Update, int64, error) {
	// 1. 各分支读取同一已提交范围，归并后再加载正文和聚合。
	var logs []locationRow
	var traces []traceRow
	var spans []spanRow
	var gaps []gapRow
	for _, entry := range []struct {
		table, key string
		rows       any
	}{
		{"log_locations", "last_seq", &logs}, {"traces", "last_seq", &traces},
		{"spans", "last_seq", &spans}, {"capture_gaps", "first_seq", &gaps},
	} {
		if err := s.updateRange(entry.table, entry.key, after).Find(entry.rows).Error; err != nil {
			return nil, after, err
		}
	}

	changed := make([]updateRow, 0, len(logs)+len(traces)+len(spans)+len(gaps))
	for i, row := range logs {
		changed = append(changed, updateRow{seq: row.LastSeq, log: &logs[i]})
	}
	for i, row := range traces {
		changed = append(changed, updateRow{seq: row.LastSeq, trace: &traces[i]})
	}
	for i, row := range spans {
		changed = append(changed, updateRow{seq: row.LastSeq, span: &spans[i]})
	}
	for i, row := range gaps {
		changed = append(changed, updateRow{seq: row.FirstSeq, gap: &gaps[i]})
	}
	slices.SortFunc(changed, func(a, b updateRow) int { return cmp.Compare(a.seq, b.seq) })
	next := s.Current.Seq
	if len(changed) >= batchCapacity {
		changed = changed[:batchCapacity]
		next = changed[len(changed)-1].seq
	}

	// 2. 聚合只为将要发送的对象计算，读事务结束后再写网络。
	var visibleTraces []traceRow
	var visibleSpans []spanRow
	for _, row := range changed {
		if row.trace != nil {
			visibleTraces = append(visibleTraces, *row.trace)
		}
		if row.span != nil {
			visibleSpans = append(visibleSpans, *row.span)
		}
	}
	summaries, err := s.summaries(visibleTraces)
	if err != nil {
		return nil, after, err
	}
	steps, err := s.spanSummaries(visibleSpans)
	if err != nil {
		return nil, after, err
	}

	result := make([]Update, 0, len(changed))
	span := 0
	for _, row := range changed {
		event := Update{Seq: row.seq}
		switch {
		case row.log != nil:
			event.Log, err = s.logRecord(*row.log)
			if err != nil {
				return nil, after, err
			}
			if event.Log == nil {
				continue
			}
		case row.trace != nil:
			event.Trace = summaries[row.trace.TraceID]
		case row.span != nil:
			event.Span = &steps[span]
			span++
		case row.gap != nil:
			gap := captureGap(*row.gap)
			event.Gap = &gap
		}
		result = append(result, event)
	}
	return result, next, nil
}

// updateRange 限定稳定的事务水位与批量，兼容实体和缺口的序号列。
func (s *Snapshot) updateRange(table, key string, after int64) *gorm.DB {
	query := s.db.Table(table).Where(clause.Gt{Column: column(key), Value: after}).
		Where(clause.Lte{Column: column(key), Value: s.Current.Seq})
	return ordered(query, false, key).Limit(batchCapacity)
}
