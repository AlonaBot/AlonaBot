package tracing

import (
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"
)

const (
	scheduledEvent     = "scheduled"
	recurringJobPrefix = "job."
	// lateLogWindow 等待组件日志管道送达调用结束前写出的日志。
	lateLogWindow = time.Second
	// idleSweepCapacity 是单个事务清理的空跑记录数。
	idleSweepCapacity = 1024
)

// recurring 报告根步骤是否为周期作业，一次性任务使用其他路由前缀。
func (s *Span) recurring() bool {
	return s.rootRow && s.step.EventType == scheduledEvent && strings.HasPrefix(s.step.Name, recurringJobPrefix)
}

// active 报告变更是否表明作业没有空跑：步骤未成功，或处理器内调用了其他步骤。
func (m mutation) active() bool {
	root := m.span.root
	return m.outcome.Status != "" && m.outcome.Status != Succeeded || m.span != root && m.span.parent != root.id
}

// hold 把尚无实际活动的周期作业留在内存，返回需要立即写入的变更。
func (s *Store) hold(batch []mutation) []mutation {
	ready := make([]mutation, 0, len(batch))
	for _, entry := range batch {
		root := entry.span.root
		switch {
		case root.recorded || !root.recurring():
			ready = append(ready, entry)
		case entry.active():
			ready = append(append(ready, s.held[root]...), entry)
			root.recorded = true
			delete(s.held, root)
		default:
			s.held[root] = append(s.held[root], entry)
		}
	}
	return ready
}

// release 写入暂存的作业，之后的变更直接入库。
func (s *Store) release(root *Span) error {
	entries := s.held[root]
	root.recorded = true
	delete(s.held, root)
	return s.write(entries)
}

// logged 查询暂存作业是否已有日志入库。日志可能先于步骤开始被索引，写入步骤时再补齐归属。
func (s *Store) logged(entries []mutation) (bool, error) {
	for _, entry := range entries {
		query := s.db.Table("log_locations").Where(eq("span_id", entry.span.id))
		if entry.call != 0 {
			query = s.db.Table("log_locations").Where(eq("session_id", entry.session)).
				Where(eq("call_id", strconv.FormatUint(entry.call, 10))).Where(eq("span_id", nil))
		}
		var records []string
		if err := query.Limit(1).Pluck("record_id", &records).Error; err != nil || len(records) != 0 {
			return len(records) != 0, err
		}
	}
	return false, nil
}

// settle 写入已有日志或采集缺口的暂存作业，丢弃已结束的空跑作业。停机时仍运行的作业照常写入。
// scanned 表示本轮检查过日志文件，运行中的作业只在此时查询日志。
func (s *Store) settle(scanned bool) error {
	indexed := s.indexed.Load()
	caughtUp := s.sealing || indexed != nil && indexed.notice == s.fileNotices.Load()
	deadline := time.Now().Add(-lateLogWindow).UnixNano()
	for root, entries := range s.held {
		last := entries[len(entries)-1]
		ended := last.span == root && last.outcome.Status != ""
		expired := ended && caughtUp && (s.sealing || last.observed < deadline)
		keep := root.gap.Load() || s.sealing && !ended
		if !keep && (scanned || expired) {
			var err error
			if keep, err = s.logged(entries); err != nil {
				return err
			}
		}
		switch {
		case keep:
			if err := s.release(root); err != nil {
				return err
			}
		case expired:
			delete(s.held, root)
		}
	}
	return nil
}

// sweepIdle 删除一批旧版本写入的空跑作业并归还空间，返回是否需要继续。
func (s *Store) sweepIdle() (bool, error) {
	var idle []struct {
		Position int64
		TraceID  string
	}
	err := s.db.Raw(`SELECT rowid AS position, trace_id FROM traces
		WHERE rowid > ? AND event_type = ? AND title LIKE ? AND status = ?
		AND NOT EXISTS (SELECT 1 FROM spans WHERE spans.trace_id = traces.trace_id AND spans.parent_span_id <> traces.root_span_id)
		AND NOT EXISTS (SELECT 1 FROM log_locations WHERE log_locations.trace_id = traces.trace_id)
		ORDER BY rowid LIMIT ?`, s.sweptTo, scheduledEvent, recurringJobPrefix+"%", Succeeded, idleSweepCapacity).Scan(&idle).Error
	if err != nil {
		return false, err
	}
	if len(idle) == 0 {
		s.swept = true
		return false, nil
	}

	ids := make([]string, len(idle))
	for i, row := range idle {
		ids[i] = row.TraceID
	}
	err = s.db.Transaction(func(tx *gorm.DB) error {
		for _, statement := range []string{
			"DELETE FROM call_bindings WHERE span_id IN (SELECT span_id FROM spans WHERE trace_id IN ?)",
			"DELETE FROM spans WHERE trace_id IN ?",
			"DELETE FROM traces WHERE trace_id IN ?",
		} {
			if err := tx.Exec(statement, ids).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return false, err
	}
	s.sweptTo = idle[len(idle)-1].Position
	return true, s.reclaim()
}
