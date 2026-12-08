package tracing

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"

	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/logging"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	// ErrCursorExpired 表示游标对应的库或日志位置已经重建。
	ErrCursorExpired = errors.New("trace cursor expired")
	// ErrCursorAhead 表示游标水位超过库已提交的范围。
	ErrCursorAhead = errors.New("trace cursor is ahead of committed data")
	// ErrTraceNotFound 表示当前快照没有请求的 Trace。
	ErrTraceNotFound = errors.New("trace not found")
	// ErrSpanNotFound 表示当前快照没有请求的 Trace 内的 Span。
	ErrSpanNotFound = errors.New("span not found in trace")
	// ErrReadUnavailable 保留无法读取 SQLite 的原因。
	ErrReadUnavailable = errors.New("trace database unavailable")
)

// Watermark 标识快照所属的库、位置修复代次和已提交水位。
type Watermark struct {
	Epoch            string `json:"epoch"`
	LocationRevision int64  `json:"location_revision"`
	Seq              int64  `json:"seq"`
}

// CaptureStatus 表示当前索引、写入和已知缺口状态。
type CaptureStatus struct {
	Index   string `json:"index"`
	Write   string `json:"write"`
	HasGaps bool   `json:"has_gaps"`
}

// Snapshot 持有请求期间的一次只读事务和用到的文件句柄。
type Snapshot struct {
	Current Watermark

	store        *Store
	db           *gorm.DB
	ctx          context.Context
	frozen       *Watermark
	files        map[string]*os.File
	missing      []string
	checkedFiles bool
	buffer       []byte // 单次扫描中复用，解码后的记录不再引用原始字节。
}

// Changed 返回下一次提交或采集状态变化时关闭的通道。
func (s *Store) Changed() <-chan struct{} {
	s.readers.Lock()
	defer s.readers.Unlock()
	return s.changed
}

// signalReaders 广播变更并让之后的读者等待下一次变更。
func (s *Store) signalReaders() {
	s.readers.Lock()
	close(s.changed)
	s.changed = make(chan struct{})
	s.readers.Unlock()
}

// Writing 报告写入协程是否仍接纳变更。
func (s *Store) Writing() bool {
	return s.accepting.Load()
}

// Read 在独立连接读取水位并运行查询，返回前释放事务与文件。
func (s *Store) Read(ctx context.Context, watermark *Watermark, read func(*Snapshot) error) error {
	var current Watermark
	err := s.reader.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Table("capture").Where(eq("id", captureID)).Take(&current).Error; err != nil {
			return fmt.Errorf("%w: %w", ErrReadUnavailable, err)
		}
		if watermark != nil {
			if watermark.Epoch != current.Epoch || watermark.LocationRevision != current.LocationRevision {
				return ErrCursorExpired
			}
			if watermark.Seq > current.Seq {
				return ErrCursorAhead
			}
		}

		snapshot := &Snapshot{Current: current, store: s, db: tx, ctx: ctx, frozen: watermark, files: make(map[string]*os.File)}
		return errors.Join(read(snapshot), snapshot.closeFiles())
	}, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		if corrupt(err) {
			return fmt.Errorf("%w: %w", ErrReadUnavailable, err)
		}
		return err
	}

	// SQLite 固定了旧位置的视图，文件修复可以在它结束前提交。
	var revision int64
	if err := s.reader.WithContext(ctx).Table("capture").Where(eq("id", captureID)).Pluck("location_revision", &revision).Error; err != nil {
		return fmt.Errorf("%w: %w", ErrReadUnavailable, err)
	}
	if revision != current.LocationRevision {
		return ErrCursorExpired
	}
	return nil
}

// closeFiles 关闭本次查询实际使用的日志文件。
func (s *Snapshot) closeFiles() error {
	var err error
	for _, file := range s.files {
		if file != nil {
			err = errors.Join(err, file.Close())
		}
	}
	return err
}

type indexCompletion struct {
	notice uint64
	seq    int64
}

// publishIndex 发布已扫描完的文件通知及读者必须看到的提交水位。
func (s *Store) publishIndex(notice uint64) {
	if prior := s.indexed.Load(); prior != nil && prior.notice == notice {
		return
	}
	s.indexed.Store(&indexCompletion{notice: notice, seq: s.state.Seq})
	s.signalReaders()
}

// captureStatus 将文件索引进度限定在本次 SQLite 快照已经读到的水位。
func (s *Snapshot) captureStatus() CaptureStatus {
	status := CaptureStatus{Index: "ready", Write: "active"}
	indexed := s.store.indexed.Load()
	if indexed == nil || indexed.notice != s.store.fileNotices.Load() || indexed.seq > s.Current.Seq {
		status.Index = "catching_up"
	}
	if !s.store.Writing() {
		status.Write = "stopped"
	}
	return status
}

// Status 从请求覆盖的时间范围和写入者的当前缺口构造列表采集状态。
func (s *Snapshot) Status(from, to *int64) (CaptureStatus, error) {
	status := s.captureStatus()
	if s.store.writeGap.Load() || s.store.lost.Load() != 0 || s.store.logLost.Load() != 0 {
		status.HasGaps = true
		return status, nil
	}

	return gapStatus(status, gapWindow(s.db.Table("capture_gaps"), from, to))
}

// gapStatus 根据给定范围报告有无已提交的缺口。
func gapStatus(status CaptureStatus, query *gorm.DB) (CaptureStatus, error) {
	var rows []struct{ ID int64 }
	err := query.Select("id").Limit(1).Find(&rows).Error
	status.HasGaps = len(rows) != 0
	return status, err
}

// gapWindow 在缺口区间与半开查询窗口相交时保留该缺口。
func gapWindow(query *gorm.DB, from, to *int64) *gorm.DB {
	if from != nil {
		query = query.Where(clause.Gte{Column: column("to_time"), Value: *from})
	}
	if to != nil {
		query = query.Where(clause.Lt{Column: column("from_time"), Value: *to})
	}
	return query
}

// members 冻结跨页成员，新快照直接使用事务已提交的可见行。
func (s *Snapshot) members(db *gorm.DB, seq string) *gorm.DB {
	if s.frozen != nil && s.frozen.Seq < s.Current.Seq {
		return db.Where(clause.Lte{Column: column(seq), Value: s.frozen.Seq})
	}
	return db
}

// positions 排除已轮转但尚未从索引删除的文件。
func (s *Snapshot) positions() *gorm.DB {
	query := s.db.Table("log_locations")
	if len(s.missing) > 0 {
		query = query.Not(inStrings("file_id", s.missing))
	}
	return query
}

// checkFiles 固定计数与正文共用的文件视图；已轮转的卷排除在外。
func (s *Snapshot) checkFiles() error {
	if s.checkedFiles {
		return nil
	}

	var files []fileRow
	if err := s.db.Table("log_files").Select("file_id", "next_offset").Find(&files).Error; err != nil {
		return err
	}
	for _, file := range files {
		if err := s.ctx.Err(); err != nil {
			return err
		}
		opened, stat, err := logging.OpenRetainedLog(s.store.logRoot, file.FileID)
		s.files[file.FileID] = opened
		switch {
		case errors.Is(err, os.ErrNotExist):
			s.missing = append(s.missing, file.FileID)
		case err != nil:
			return fmt.Errorf("open indexed log snapshot: %w", err)
		case stat.Size() < file.NextOffset:
			s.store.Wake()
			return ErrCursorExpired
		}
	}
	s.checkedFiles = true
	return nil
}

// logBody 读取已索引位置；已删除的文件以空正文表示。
func (s *Snapshot) logBody(row locationRow) ([]byte, error) {
	if err := s.ctx.Err(); err != nil {
		return nil, err
	}
	file, known := s.files[row.FileID]
	if !known {
		var err error
		file, _, err = logging.OpenRetainedLog(s.store.logRoot, row.FileID)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("open indexed log file: %w", err)
		}
		s.files[row.FileID] = file
	}
	if file == nil {
		return nil, nil
	}

	const chunk = 32 * 1024
	if int64(cap(s.buffer)) < row.Length {
		s.buffer = make([]byte, row.Length)
	}
	body := s.buffer[:row.Length]
	for at := 0; at < len(body); at += chunk {
		if err := s.ctx.Err(); err != nil {
			return nil, err
		}
		if _, err := file.ReadAt(body[at:min(at+chunk, len(body))], row.Offset+int64(at)); err != nil {
			if errors.Is(err, io.EOF) {
				s.store.Wake()
				return nil, ErrCursorExpired
			}
			return nil, fmt.Errorf("read indexed log file: %w", err)
		}
	}
	return body, nil
}

// indexedLog 优先展示索引编号，无索引编号时保留 Core 原始日志的展示编号。
func indexedLog(row locationRow, body []byte) (*LogRecord, error) {
	record, err := logging.ParseIndexedRecord(body, row.LocalDay)
	if err != nil {
		return nil, fmt.Errorf("decode retained log: %w", err)
	}
	trace := row.TraceID
	if trace == nil && record.TraceID != "" && row.Source == logging.ComponentCore {
		component := record.Attrs[logging.KeyComponent]
		// Core 生成的 Adapter 摘要也归 Core 来源。同名组件仍使用索引编号。
		if component == logging.ComponentCore || (component == logging.ComponentAdapter && record.Attrs[logging.KeyPluginID] == nil) {
			trace = textPointer(canonicalHexID(record.TraceID, validate.TraceIDLen))
		}
	}
	return &LogRecord{RecordID: row.RecordID, Seq: row.LastSeq, Time: recordedTime(row.LoggedAt), Level: recordLevel(record.Level), Source: row.Source, Message: record.Message, Attrs: record.Attrs, TraceID: trace, SpanID: row.SpanID}, nil
}

// logRecord 读取一条完整日志，跳过已经轮转的文件。
func (s *Snapshot) logRecord(row locationRow) (*LogRecord, error) {
	body, err := s.logBody(row)
	if err != nil || body == nil {
		return nil, err
	}
	return indexedLog(row, body)
}

// column 保留受控标识符的表限定名及列名。
func column(name string) clause.Column {
	for i := 0; i < len(name); i++ {
		if name[i] == '.' {
			return clause.Column{Table: name[:i], Name: name[i+1:]}
		}
	}
	return clause.Column{Name: name}
}

// inStrings 按绑定参数匹配一组身份。
func inStrings(name string, values []string) clause.IN {
	out := make([]any, len(values))
	for i, value := range values {
		out[i] = value
	}
	return clause.IN{Column: column(name), Values: out}
}

// ordered 应用确定的索引顺序或其反向。
func ordered(db *gorm.DB, descending bool, keys ...string) *gorm.DB {
	columns := make([]clause.OrderByColumn, len(keys))
	for i, key := range keys {
		columns[i] = clause.OrderByColumn{Column: column(key), Desc: descending}
	}
	return db.Clauses(clause.OrderBy{Columns: columns})
}

type tupleRange struct {
	keys   []string
	values []any
	older  bool
}

// Build 将游标复合键转换为 SQLite 的严格范围条件。
func (r tupleRange) Build(b clause.Builder) {
	_ = b.WriteByte('(')
	for i, key := range r.keys {
		if i != 0 {
			_ = b.WriteByte(',')
		}
		b.WriteQuoted(column(key))
	}
	if r.older {
		_, _ = b.WriteString(") < (")
	} else {
		_, _ = b.WriteString(") > (")
	}
	for i, value := range r.values {
		if i != 0 {
			_ = b.WriteByte(',')
		}
		b.AddVar(b, value)
	}
	_ = b.WriteByte(')')
}

type exists struct {
	query *gorm.DB
	not   bool
}

// Build 写入相关查询的存在性条件，子查询由 GORM 生成。
func (e exists) Build(b clause.Builder) {
	if e.not {
		_, _ = b.WriteString("NOT ")
	}
	_, _ = b.WriteString("EXISTS (")
	b.AddVar(b, e.query)
	_ = b.WriteByte(')')
}

// Key 保存不同列表使用的不可变位置，HTTP 只在游标内使用。
type Key struct {
	Day    string `json:"day,omitempty"`
	Volume int    `json:"volume,omitempty"`
	Offset int64  `json:"offset,omitempty"`
	Time   int64  `json:"time,omitempty"`
	ID     string `json:"id,omitempty"`
	Trace  bool   `json:"trace,omitempty"`
}

// PageRequest 选择展示方向、锚点和经管理入口处理后的页大小。
type PageRequest struct {
	Anchor   *Key
	Previous bool
	Limit    int
}

// Page 保存按展示顺序排列的记录与可继续翻页的边界。
type Page[T any] struct {
	Rows           []T
	Previous, Next *Key
}

type keyed[T any] struct {
	key   Key
	value T
}

// pageFrom 恢复展示顺序并从已探测到的边界构造前后页。
func pageFrom[T any](rows []keyed[T], page PageRequest) Page[T] {
	extra := len(rows) > page.Limit
	rows = rows[:min(len(rows), page.Limit)]
	if page.Previous {
		slices.Reverse(rows)
	}
	out := Page[T]{Rows: make([]T, len(rows))}
	for i, row := range rows {
		out.Rows[i] = row.value
	}
	if len(rows) > 0 {
		if (page.Previous && extra) || (!page.Previous && page.Anchor != nil) {
			out.Previous = &rows[0].key
		}
		if (!page.Previous && extra) || page.Previous {
			out.Next = &rows[len(rows)-1].key
		}
	}
	return out
}
