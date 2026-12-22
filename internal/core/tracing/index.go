package tracing

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/logging"
)

const retentionDate = "2006-01-02"

// index 补齐一批连续原始记录，保留检查点和索引的原子性。
func (s *Store) index() (bool, error) {
	files, err := logging.IndexFiles(s.options.Dir)
	if err != nil {
		return false, err
	}

	var checkpoints []fileRow
	if err := s.db.Table("log_files").Find(&checkpoints).Error; err != nil {
		return false, err
	}
	present := make(map[string]int64, len(files))
	for _, file := range files {
		present[file.Name] = file.Size
	}
	offsets := make(map[string]int64, len(checkpoints))
	for _, file := range checkpoints {
		size, exists := present[file.FileID]
		if !exists || size < file.NextOffset {
			if err := s.removeFile(file, exists); err != nil {
				return false, err
			}
			continue
		}
		offsets[file.FileID] = file.NextOffset
	}

	logLost, spanLost := s.logLost.Swap(0), s.lost.Swap(0)
	if logLost != 0 || spanLost != 0 {
		err := s.commit(func(tx *gorm.DB, state *captureRow) error { return s.captureLoss(tx, state, logLost, spanLost) })
		if err != nil {
			s.logLost.Add(logLost)
			s.lost.Add(spanLost)
			return false, err
		}
	}

	for _, file := range files {
		offset := offsets[file.Name]
		if offset >= file.Size {
			continue
		}
		file.Sealed = file.Sealed || s.sealing
		records, err := logging.ReadIndex(s.logRoot, file, offset, batchCapacity)
		if errors.Is(err, os.ErrNotExist) {
			return true, nil
		}
		if err != nil {
			return false, err
		}
		if len(records) == 0 {
			continue
		}
		err = s.commit(func(tx *gorm.DB, state *captureRow) error {
			for _, record := range records {
				if err := indexRecord(tx, state, file, record); err != nil {
					return err
				}
				offset = record.Offset + record.Length
			}
			row := fileRow{FileID: file.Name, LocalDay: file.Day, Volume: file.Volume, NextOffset: offset}
			return tx.Table("log_files").Clauses(clause.OnConflict{UpdateAll: true}).Create(&row).Error
		})
		return true, err
	}

	return false, nil
}

// maintain 在结构化提交和文件回放之间检查日期、保留天数和标称磁盘预算。
func (s *Store) maintain() (bool, error) {
	// 天数改变后当天重新清理，出错时下一轮继续。
	if retention := s.settings(); retention != s.retention {
		s.retention, s.lastPruneDay = retention, ""
	}
	today := time.Now().Format(retentionDate)
	info, err := os.Stat(filepath.Join(s.options.Dir, databaseName))
	if err != nil {
		return false, err
	}
	wal, err := os.Stat(filepath.Join(s.options.Dir, databaseName+"-wal"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	physical := info.Size()
	if wal != nil {
		physical += wal.Size()
	}
	pressure := physical > s.options.MaxTotal
	if today == s.lastPruneDay && !pressure {
		return false, nil
	}
	more, err := s.prune(pressure)
	if more {
		s.lastPruneDay = ""
	} else if err == nil {
		s.lastPruneDay = today
	}
	return more, err
}

// canonicalHexID 只接纳十六进制且字节长度符合协议的提示。
func canonicalHexID(value string, size int) string {
	if len(value) != size*2 {
		return ""
	}
	if raw, err := hex.DecodeString(value); err == nil {
		return hex.EncodeToString(raw)
	}
	return ""
}

// indexRecord 以文件位置保存预先核对的记录和可信调用关联。
func indexRecord(tx *gorm.DB, state *captureRow, file logging.IndexFile, record logging.IndexedRecord) error {
	if record.Err != nil {
		count := uint64(1)
		return saveGap(tx, state, "unreadable_log_record", state.Observed, time.Now().UnixNano(), &count, "", file.Name)
	}
	hint := canonicalHexID(record.TraceID, validate.TraceIDLen)
	recordID, span, trace := record.RecordID, textPointer(record.SpanID), (*string)(nil)
	if recordID == "" {
		recordID = "legacy/" + file.Name + "/" + strconv.FormatInt(record.Offset, 10)
		legacySession, _ := record.Attrs[logging.KeySessionID].(string)
		record.SessionID = canonicalHexID(legacySession, validate.SessionIDLen)
		var numeric string
		switch value := record.Attrs["call_id"].(type) {
		case string:
			numeric = value
		case json.Number:
			numeric = value.String()
		}
		if call, err := strconv.ParseUint(numeric, 10, 64); err == nil && call != 0 && record.SessionID != "" {
			record.CallID = strconv.FormatUint(call, 10)
		}
	}
	switch {
	case span != nil:
		var row spanRow
		err := tx.Table("spans").Select("trace_id").Where(eq("span_id", *span)).Take(&row).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		trace = row.TraceID
		epoch := canonicalHexID(record.TraceEpoch, validate.TraceIDLen)
		if errors.Is(err, gorm.ErrRecordNotFound) && record.SessionID == "" && epoch != "" && epoch != state.Epoch {
			recoveredID := canonicalHexID(record.CoreTraceID, validate.TraceIDLen)
			if recoveredID != "" {
				trace, err = historicalTrace(tx, state, record, recoveredID, "recovered_logs_only", true)
				if err != nil {
					return err
				}
			}
		}
	case record.SessionID != "" && record.CallID != "":
		var row bindingRow
		err := tx.Table("call_bindings").Where(eq("session_id", record.SessionID)).Where(eq("call_id", record.CallID)).Take(&row).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if err == nil && (row.TraceID == nil || hint == "" || hint == *row.TraceID) {
			trace, span = row.TraceID, &row.SpanID
		}
	}
	if trace == nil && span == nil && record.RecordID == "" && hint != "" {
		var err error
		trace, err = historicalTrace(tx, state, record, hint, "legacy_logs_only", false)
		if err != nil {
			return err
		}
	}

	pendingHint := ""
	if span == nil && record.SessionID != "" && record.CallID != "" {
		pendingHint = hint
	}

	instance, _ := record.Attrs[logging.KeyInstanceID].(string)
	seq := state.next()
	row := locationRow{RecordID: recordID, FileID: file.Name, LocalDay: file.Day, Volume: file.Volume, Offset: record.Offset,
		Length: record.Length, LoggedAt: record.Time.UnixNano(), Source: record.Source, InstanceID: instance, Level: int(record.Level),
		TraceID: trace, SpanID: span, SessionID: record.SessionID, CallID: record.CallID, TraceHint: pendingHint, FirstSeq: seq, LastSeq: seq}
	if err := tx.Table("log_locations").Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "record_id"}}, DoNothing: true}).Create(&row).Error; err != nil {
		return err
	}
	if trace != nil {
		return tx.Table("traces").Where(eq("trace_id", *trace)).UpdateColumn("last_seq", state.next()).Error
	}
	return nil
}

// historicalTrace 创建无 Span 的历史分组；已有活动调用的身份不能由日志补挂。
func historicalTrace(tx *gorm.DB, state *captureRow, record logging.IndexedRecord, id, reason string, incomplete bool) (*string, error) {
	seq := state.next()
	row := traceRow{TraceID: id, Source: record.Source, StartedAt: record.Time.UnixNano(), ObservedAt: record.Time.UnixNano(),
		Reason: reason, Incomplete: incomplete, FirstSeq: seq, LastSeq: seq}
	inserted := tx.Table("traces").Clauses(clause.OnConflict{DoNothing: true}).Create(&row)
	if inserted.Error != nil {
		return nil, inserted.Error
	}
	if inserted.RowsAffected == 0 {
		var previous traceRow
		if err := tx.Table("traces").Select("root_span_id", "incomplete").Where(eq("trace_id", id)).Take(&previous).Error; err != nil {
			return nil, err
		}
		if previous.RootSpanID != nil {
			return nil, nil
		}
		if incomplete && !previous.Incomplete {
			if err := tx.Table("traces").Where(eq("trace_id", id)).UpdateColumns(map[string]any{
				"reason": reason, "incomplete": true,
			}).Error; err != nil {
				return nil, err
			}
		}
	}
	return &id, nil
}

// removeFile 淘汰已移除或变短的文件位置；变短时从零重建。
func (s *Store) removeFile(file fileRow, short bool) error {
	return s.commit(func(tx *gorm.DB, state *captureRow) error {
		var traces []string
		query := tx.Table("log_locations").Where(eq("file_id", file.FileID))
		if err := tx.Table("log_locations").Where(eq("file_id", file.FileID)).Where(clause.Neq{Column: "trace_id", Value: nil}).Distinct().Pluck("trace_id", &traces).Error; err != nil {
			return err
		}
		if err := expireTraces(tx, state, traces); err != nil {
			return err
		}
		if err := query.Delete(&locationRow{}).Error; err != nil {
			return err
		}
		if err := tx.Table("log_files").Where(eq("file_id", file.FileID)).Delete(&fileRow{}).Error; err != nil {
			return err
		}
		if short {
			state.LocationRevision++
			return saveGap(tx, state, "log_file_shortened", state.Observed, time.Now().UnixNano(), nil, "", file.FileID)
		}
		return nil
	})
}

// expireTraces 标记仍可查询但已有部分保留记录过期的根。
func expireTraces(tx *gorm.DB, state *captureRow, ids []string) error {
	for _, id := range ids {
		if err := tx.Table("traces").Where(eq("trace_id", id)).UpdateColumns(map[string]any{
			"expired": true, "last_seq": state.next(),
		}).Error; err != nil {
			return err
		}
	}
	return nil
}

// prune 按日志日期和独立大小预算回收最旧的派生记录。
func (s *Store) prune(pressure bool) (bool, error) {
	now := time.Now()
	oldest := now.AddDate(0, 0, -s.options.MaxAgeDays).Format(retentionDate)
	cutoff, err := time.ParseInLocation(retentionDate, oldest, time.Local)
	if err != nil {
		return false, err
	}

	// 1. 清完到期内容再统计有效页，避免用清理前的占用提前删除记录。
	if more, err := s.expireExecutions(now); more || err != nil {
		return more, err
	}
	var pages, free, pageSize int64
	for _, probe := range []struct {
		sql   string
		value *int64
	}{
		{"PRAGMA page_count", &pages}, {"PRAGMA freelist_count", &free}, {"PRAGMA page_size", &pageSize},
	} {
		if err := s.db.Raw(probe.sql).Scan(probe.value).Error; err != nil {
			return false, err
		}
	}
	var spans []spanRow
	var locations []locationRow
	var summaries []traceRow
	over := (pages-free)*pageSize > s.options.MaxTotal

	// 2. 内容优先回收；没有内容时，执行信息与其他追踪数据按同一预算分批清理。
	var trimmed bool
	if over {
		var content bool
		content, trimmed, err = s.trimExecutions()
		if err != nil || content {
			return content, err
		}
	}
	spanQuery := s.db.Table("spans").Where(clause.Neq{Column: "status", Value: Running})
	locationQuery := s.db.Table("log_locations")
	traceQuery := s.db.Table("traces").Where(clause.Neq{Column: "status", Value: Running})
	if !over {
		spanQuery = spanQuery.Where(clause.Lt{Column: "observed_at", Value: cutoff.UnixNano()})
		locationQuery = locationQuery.Where(clause.Lt{Column: "local_day", Value: oldest})
		traceQuery = traceQuery.Where(clause.Lt{Column: "observed_at", Value: cutoff.UnixNano()})
	}
	if err := spanQuery.Order("observed_at, span_id").Limit(batchCapacity).Find(&spans).Error; err != nil {
		return false, err
	}
	if err := locationQuery.Order("local_day, volume, offset").Limit(batchCapacity).Find(&locations).Error; err != nil {
		return false, err
	}
	if err := traceQuery.Order("observed_at, trace_id").Limit(batchCapacity).Find(&summaries).Error; err != nil {
		return false, err
	}
	if len(spans)+len(locations)+len(summaries) == 0 {
		deleted := s.db.Table("capture_gaps").Where(clause.Lt{Column: "to_time", Value: cutoff.UnixNano()}).Delete(&gapRow{})
		if deleted.Error != nil {
			return false, deleted.Error
		}
		if deleted.RowsAffected > 0 {
			s.signalReaders()
		}
		if pressure || (free > 0 && pages*pageSize > s.options.MaxTotal) {
			return trimmed, s.reclaim()
		}
		return trimmed, nil
	}

	var removed bool
	err = s.commit(func(tx *gorm.DB, state *captureRow) error {
		ids := map[string]bool{}
		for _, row := range spans {
			if row.TraceID != nil {
				ids[*row.TraceID] = true
			}
			if err := tx.Table("call_bindings").Where(eq("span_id", row.SpanID)).Delete(&bindingRow{}).Error; err != nil {
				return err
			}
			if err := tx.Table("spans").Delete(&row).Error; err != nil {
				return err
			}
			removed = true
		}
		for _, row := range locations {
			if row.TraceID != nil {
				ids[*row.TraceID] = true
			}
			if err := tx.Table("log_locations").Delete(&row).Error; err != nil {
				return err
			}
			removed = true
		}
		for _, row := range summaries {
			var count int64
			for _, table := range []string{"spans", "log_locations"} {
				if err := tx.Table(table).Where(eq("trace_id", row.TraceID)).Limit(1).Count(&count).Error; err != nil {
					return err
				}
				if count > 0 {
					break
				}
			}
			if count != 0 {
				continue
			}
			if err := tx.Table("traces").Delete(&row).Error; err != nil {
				return err
			}
			delete(ids, row.TraceID)
			removed = true
		}
		for id := range ids {
			if err := expireTraces(tx, state, []string{id}); err != nil {
				return err
			}
		}
		return tx.Table("capture_gaps").Where(clause.Lt{Column: "to_time", Value: cutoff.UnixNano()}).Delete(&gapRow{}).Error
	})
	if err != nil {
		return false, err
	}
	if pressure {
		if err := s.reclaim(); err != nil {
			return false, err
		}
	}
	return trimmed || removed && (over || len(spans) == batchCapacity || len(locations) == batchCapacity || len(summaries) == batchCapacity), nil
}

// reclaim 归还派生库空闲页，并允许 SQLite 截断已完成的 WAL。
func (s *Store) reclaim() (result error) {
	if err := s.db.Exec("PRAGMA incremental_vacuum").Error; err != nil {
		return err
	}
	connection, err := s.db.DB()
	if err != nil {
		return err
	}
	conn, err := connection.Conn(context.Background())
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, conn.Close()) }()

	// 长查询可短暂保留旧的 WAL 视图，检查点应跳过等待以免停住写入协程。
	ctx := context.Background()
	var wait int
	if err := conn.QueryRowContext(ctx, "PRAGMA busy_timeout").Scan(&wait); err != nil {
		return err
	}
	if _, err := conn.ExecContext(ctx, "PRAGMA busy_timeout=0"); err != nil {
		return err
	}
	defer func() {
		_, err := conn.ExecContext(ctx, "PRAGMA busy_timeout="+strconv.Itoa(wait))
		result = errors.Join(result, err)
	}()
	var busy, log, checkpointed int
	return conn.QueryRowContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &log, &checkpointed)
}
