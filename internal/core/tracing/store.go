package tracing

import (
	"crypto/rand"
	"database/sql"
	_ "embed"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/libtnb/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
	modern "modernc.org/sqlite"
	sqlitecodes "modernc.org/sqlite/lib"

	"github.com/AlonaBot/AlonaBot/internal/core/logging"
)

const (
	databaseName          = "trace.sqlite"
	schemaVersion         = 1
	captureID             = 1
	queueCapacity         = 3072
	batchCapacity         = 128
	terminalRetryInterval = time.Second
)

//go:embed sql/schema.sql
var schema string

//go:embed sql/additions.sql
var additions string

var errSchemaVersion = errors.New("unrecognized trace database schema")

type mutation struct {
	span                    *Span
	outcome                 Outcome
	session, phase, matched string
	call                    uint64
	observed                int64
	delta                   bool
}

// Store 独立保存调用追踪，业务只接触内存队列。
type Store struct {
	options      logging.FileOptions
	settings     func() Retention // 读取当前设置中的保留天数。
	retention    Retention        // 写入协程最近采用的保留天数。
	logRoot      *os.Root
	db           *gorm.DB
	reader       *gorm.DB
	readers      sync.Mutex // 只保护读侧通知通道的替换。
	changed      chan struct{}
	fileNotices  atomic.Uint64
	indexed      atomic.Pointer[indexCompletion]
	writeGap     atomic.Bool
	report       func(error)
	queue        chan mutation
	clear        chan *clearRequest
	wake         chan struct{}
	stop         chan struct{}
	done         chan struct{}
	accepting    atomic.Bool
	lost         atomic.Uint64
	logLost      atomic.Uint64
	submit       sync.RWMutex // 只连接提交和停止，持有时不会访问文件或数据库。
	failure      error        // 写入协程结束后读取。
	epoch        string       // 启动后固定，供 Core 日志重建分组。
	state        captureRow   // 写入协程独占。
	sealing      bool
	running      map[*Span]struct{} // 仅写入者拥有的已提交运行步骤。
	repair       atomic.Bool
	held         map[*Span][]mutation // 写入协程暂存的周期作业，确认有实际活动后才写入。
	swept        bool                 // 写入协程已检查完旧的空跑记录。
	sweptTo      int64                // 旧空跑记录的清理进度。
	lastPruneDay string               // 写入协程的最近日期清理点。
}

// Open 验证或创建追踪库，标记上次中断并开始回放保留日志。
// 每次维护都通过 retention 读取保留天数，修改后调用 [Store.Wake] 立即按新天数清理。
func Open(options logging.FileOptions, retention func() Retention, report func(error)) (_ *Store, failure error) {
	if err := os.MkdirAll(options.Dir, 0o700); err != nil {
		return nil, fmt.Errorf("create trace directory: %w", err)
	}
	root, err := os.OpenRoot(options.Dir)
	if err != nil {
		return nil, fmt.Errorf("open log directory: %w", err)
	}
	defer func() {
		if failure != nil {
			failure = errors.Join(failure, root.Close())
		}
	}()

	path := filepath.Join(options.Dir, databaseName)
	err = inspect(path)
	replaced := err != nil && (errors.Is(err, errSchemaVersion) || corrupt(err))
	if replaced {
		if archiveError := archive(path); archiveError != nil {
			return nil, errors.Join(err, archiveError)
		}
		report(fmt.Errorf("replaced unreadable trace database: %w", err))
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}

	db, err := openDatabase(path)
	if err != nil {
		return nil, err
	}
	reader, err := gorm.Open(sqlite.Open(databaseURI(path)+"?mode=ro"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		connection, _ := db.DB()
		return nil, errors.Join(fmt.Errorf("open read-only trace database: %w", err), connection.Close())
	}
	s := &Store{options: options, settings: retention, logRoot: root, db: db, reader: reader, changed: make(chan struct{}), held: make(map[*Span][]mutation), report: report, queue: make(chan mutation, queueCapacity), clear: make(chan *clearRequest), wake: make(chan struct{}, 1), stop: make(chan struct{}), done: make(chan struct{})}
	if err := s.begin(replaced); err != nil {
		connection, _ := db.DB()
		readConnection, _ := reader.DB()
		return nil, errors.Join(err, connection.Close(), readConnection.Close())
	}
	s.epoch = s.state.Epoch
	s.accepting.Store(true)
	s.Wake()
	go s.run()
	return s, nil
}

// inspect 只读检查已存在库的版本和 SQLite 完整性。
func inspect(path string) (result error) {
	// 1. 只读打开已有追踪库，避免检查时创建或改写文件。
	if _, err := os.Stat(path); err != nil {
		return err
	}
	db, err := sql.Open("sqlite", databaseURI(path)+"?mode=ro")
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, db.Close()) }()

	// 2. 核对 SQLite 完整性，失败时不再读取库版本。
	var check string
	if err := db.QueryRow("PRAGMA quick_check").Scan(&check); err != nil {
		return fmt.Errorf("check trace database: %w", err)
	}
	if check != "ok" {
		return fmt.Errorf("%w: %s", errSchemaVersion, check)
	}

	// 3. 核对 capture 表和版本，区分格式不兼容与其他读取故障。
	var count, version int
	if err := db.QueryRow("SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='capture'").Scan(&count); err != nil {
		return err
	}
	if count == 0 {
		return errSchemaVersion
	}
	if err := db.QueryRow("SELECT version FROM capture WHERE id=1").Scan(&version); err != nil {
		if errors.Is(err, sql.ErrNoRows) || sqliteCode(err) == sqlitecodes.SQLITE_ERROR {
			return errors.Join(errSchemaVersion, err)
		}
		return err
	}
	if version != schemaVersion {
		return fmt.Errorf("%w: %d", errSchemaVersion, version)
	}
	return nil
}

// sqliteCode 返回 SQLite 主错误码，其他错误返回零值。
func sqliteCode(err error) int {
	var driverError *modern.Error
	if errors.As(err, &driverError) {
		return driverError.Code() & 0xff
	}
	return 0
}

// corrupt 从驱动错误识别不能继续写入的库。
func corrupt(err error) bool {
	return sqliteCode(err) == sqlitecodes.SQLITE_CORRUPT || sqliteCode(err) == sqlitecodes.SQLITE_NOTADB
}

// archive 留下最近一份坏库和对应 sidecar，避免旧事务写入新库。
func archive(path string) error {
	destination := path + ".corrupt"
	for _, suffix := range []string{"-wal", "-shm", ""} {
		err := os.Rename(path+suffix, destination+suffix)
		if errors.Is(err, os.ErrNotExist) && suffix != "" {
			err = os.Remove(destination + suffix)
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
		}
		if err != nil {
			return fmt.Errorf("archive trace database: %w", err)
		}
	}
	return nil
}

// databaseURI 转义 SQLite URI 中的路径分隔符和查询参数字符。
func databaseURI(path string) string {
	return (&url.URL{Scheme: "file", Path: filepath.ToSlash(path)}).String()
}

// openDatabase 以单写连接打开 WAL 库，首次创建固定权限和版本表。
func openDatabase(path string) (*gorm.DB, error) {
	// 1. 以私有权限创建新库文件，同时区分已有库。
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	fresh := err == nil
	if fresh {
		if err := file.Close(); err != nil {
			return nil, err
		}
	} else if !errors.Is(err, os.ErrExist) {
		return nil, err
	}

	// 2. 打开单连接写库；新库在建表前启用增量清理。
	uri := databaseURI(path) + "?_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)"
	if fresh {
		uri += "&_pragma=auto_vacuum(INCREMENTAL)"
	}
	db, err := gorm.Open(sqlite.Open(uri), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		return nil, fmt.Errorf("open trace database: %w", err)
	}
	connection, err := db.DB()
	if err != nil {
		return nil, err
	}
	connection.SetMaxOpenConns(1)

	// 3. 仅为新库初始化 Schema 和采集代次，并在同一事务中提交。
	if fresh {
		err = db.Transaction(func(tx *gorm.DB) error {
			if err := tx.Exec(schema).Error; err != nil {
				return err
			}
			var id [16]byte
			rand.Read(id[:])
			return tx.Table("capture").Create(&captureRow{ID: captureID, Version: schemaVersion, Epoch: hex.EncodeToString(id[:]), Clean: true}).Error
		})
		if err != nil {
			return nil, errors.Join(err, connection.Close())
		}
	}
	if err := db.Exec(additions).Error; err != nil {
		return nil, errors.Join(err, connection.Close())
	}
	return db, nil
}

// eq 构造 GORM 的等值字段条件。
func eq(column string, value any) clause.Eq {
	return clause.Eq{Column: clause.Column{Name: column}, Value: value}
}

// begin 记录重启缺口、未结束步骤及本次未封存的采集周期。
func (s *Store) begin(replaced bool) error {
	if err := s.db.Table("capture").Where(eq("id", captureID)).Take(&s.state).Error; err != nil {
		return err
	}
	now := time.Now().UnixNano()
	return s.commit(func(tx *gorm.DB, state *captureRow) error {
		if replaced {
			if err := saveGap(tx, state, "database_rebuilt", 0, now, nil, "", ""); err != nil {
				return err
			}
		}
		if !state.Clean {
			if err := saveGap(tx, state, "unclean_shutdown", state.Observed, now, nil, "", ""); err != nil {
				return err
			}
		}
		if err := interrupt(tx, state); err != nil {
			return err
		}
		state.Clean = false
		return nil
	})
}

// next 在当前事务中分配单调更新序号。
func (r *captureRow) next() int64 {
	r.Seq++
	return r.Seq
}

// commit 原子发布数据变更和水位；失败事务不会推进内存水位。
func (s *Store) commit(change func(*gorm.DB, *captureRow) error) error {
	next := s.state
	err := s.db.Transaction(func(tx *gorm.DB) error {
		if err := change(tx, &next); err != nil {
			return err
		}
		next.Observed = time.Now().UnixNano()
		return tx.Table("capture").Where(eq("id", captureID)).UpdateColumns(map[string]any{
			"seq": next.Seq, "location_revision": next.LocationRevision, "observed": next.Observed, "clean": next.Clean,
		}).Error
	})
	if err == nil {
		notify := s.state.Seq != next.Seq || s.state.LocationRevision != next.LocationRevision
		s.state = next
		if notify {
			s.signalReaders()
		}
	}
	return err
}

// saveGap 保存已知的缺口范围和可确定的数量。
func saveGap(tx *gorm.DB, state *captureRow, reason string, from, to int64, count *uint64, trace, file string) error {
	row := gapRow{Reason: reason, FromTime: from, ToTime: to, Count: count, TraceID: textPointer(trace), FileID: textPointer(file), FirstSeq: state.next()}
	return tx.Table("capture_gaps").Create(&row).Error
}

// offer 在定长队列接纳一步变更，满载时记录缺口并立即返回。
func (s *Store) offer(entry mutation) {
	s.submit.RLock()
	defer s.submit.RUnlock()
	if !s.accepting.Load() {
		return
	}
	select {
	case s.queue <- entry:
	default:
		if s.markLost(entry) {
			s.lost.Add(1)
		}
		s.Wake()
	}
}

// markLost 记录丢失的终态，以便从已提交的运行步骤定位并回补。
func (s *Store) markLost(entry mutation) bool {
	entry.span.root.gap.Store(true)
	if entry.outcome.Status == "" {
		return true
	}
	first := !entry.span.lostTerminal.Swap(true)
	s.repair.Store(true)
	return first
}

// reconcile 重放已持久化开始记录的丢失终态，不保留未被接纳的调用队列。
func (s *Store) reconcile() error {
	if !s.repair.Swap(false) {
		return nil
	}
	batch := make([]mutation, 0, batchCapacity)
	for span := range s.running {
		if !span.lostTerminal.Load() {
			continue
		}
		if terminal := span.terminal.Load(); terminal != nil {
			batch = append(batch, *terminal)
		}
		if len(batch) == batchCapacity {
			if err := s.write(batch); err != nil {
				return err
			}
			batch = batch[:0]
		}
	}
	if len(batch) == 0 {
		return nil
	}
	return s.write(batch)
}

// Wake 合并执行记录写入、分批清理及日志追加和轮转通知，文件内容不进入队列。
func (s *Store) Wake() {
	s.fileNotices.Add(1)
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// LogFailure 累计原文件出口未写入的日志。
func (s *Store) LogFailure() {
	s.logLost.Add(1)
	s.Wake()
}

// Close 停止采集、写完已接纳的数据并关闭 SQLite。
func (s *Store) Close() (failure error) {
	defer func() { failure = errors.Join(failure, s.logRoot.Close()) }()
	s.submit.Lock()
	s.accepting.Store(false)
	close(s.stop)
	s.submit.Unlock()
	<-s.done
	connection, err := s.db.DB()
	if err != nil {
		return errors.Join(s.failure, err)
	}
	reader, err := s.reader.DB()
	if err != nil {
		return errors.Join(s.failure, err, connection.Close())
	}
	return errors.Join(s.failure, reader.Close(), connection.Close())
}

// run 串行提交就绪变更，交错推进日志文件尾部和保留。
func (s *Store) run() {
	defer func() {
		close(s.done)
		s.signalReaders()
	}()
	batch := make([]mutation, 0, batchCapacity)
	var timer *time.Timer
	var retry <-chan time.Time
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()
	for {
		var scan bool
		select {
		case first := <-s.queue:
			batch = append(batch[:0], first)
			batch = s.drain(batch, batchCapacity)
		case req := <-s.clear:
			err := s.handleClear(req, batch)
			req.done <- err
			if corrupt(err) {
				s.accepting.Store(false)
				s.failure = err
				return
			}
			if s.repair.Load() {
				s.Wake()
			}
			continue
		case <-s.wake:
			scan = true
		case <-retry:
			retry = nil
		case <-s.stop:
			s.failure = s.seal(batch[:0])
			if s.failure != nil {
				s.report(s.failure)
			}
			return
		}
		var err error
		if ready := s.hold(batch); len(ready) > 0 {
			err = s.write(ready)
		}
		batch = batch[:0]
		if err == nil {
			err = s.reconcile()
		}
		if err == nil {
			var more bool
			more, err = s.maintain()
			if more && err == nil {
				s.Wake()
			}
		}
		if err == nil && scan {
			notice := s.fileNotices.Load()
			more, indexErr := s.index()
			err = indexErr
			if err == nil {
				if more {
					s.Wake()
				} else {
					s.publishIndex(notice)
				}
			}
			// 日志追平后才能判断旧记录是否空跑。
			if err == nil && !more && !s.swept {
				more, err = s.sweepIdle()
				if more {
					s.Wake()
				}
			}
		}
		if err == nil {
			err = s.settle(scan)
		}
		if s.writeGap.Swap(err != nil) != (err != nil) {
			s.signalReaders()
		}
		if err != nil {
			s.report(fmt.Errorf("trace write failed: %w", err))
			if corrupt(err) {
				s.accepting.Store(false)
				s.failure = err
				return
			}
		}
		// 只在仍有待回补终态时，独立于业务和日志安排下一次检查。
		if s.repair.Load() {
			if retry == nil {
				if timer == nil {
					timer = time.NewTimer(terminalRetryInterval)
				} else {
					timer.Reset(terminalRetryInterval)
				}
				retry = timer.C
			}
		} else if retry != nil {
			timer.Stop()
			retry = nil
		}

	}
}

// drain 批量读取当前就绪变更，空队列时立即提交。
func (s *Store) drain(batch []mutation, limit int) []mutation {
	for len(batch) < limit {
		select {
		case next := <-s.queue:
			batch = append(batch, next)
		default:
			return batch
		}
	}
	return batch
}

// flushPending 由唯一的消费者分批提交此刻已接收的变更，后续提交留到清理后处理。
func (s *Store) flushPending(batch []mutation) error {
	var result error
	for pending := len(s.queue); pending > 0; pending -= len(batch) {
		batch = s.drain(batch[:0], min(pending, batchCapacity))
		ready := s.hold(batch)
		if len(ready) == 0 {
			continue
		}
		if err := s.write(ready); err != nil {
			result = errors.Join(result, err)
			if corrupt(err) {
				return result
			}
		}
	}
	return result
}

// seal 在生产者停止后排空队列、补齐文件尾并封存启动标记。
func (s *Store) seal(batch []mutation) error {
	// 1. 写入队列中剩余的变更，保留故障。库损坏时停止写入。
	s.sealing = true
	result := s.flushPending(batch)
	if corrupt(result) {
		return result
	}

	// 2. 补写已有持久化开始记录的 Span 的丢失终态，再索引剩余日志并处理暂存的周期作业。
	if err := s.reconcile(); err != nil {
		return errors.Join(result, err)
	}
	for {
		more, err := s.index()
		if err != nil {
			return errors.Join(result, err)
		}
		if !more {
			break
		}
	}
	if err := s.settle(true); err != nil {
		return errors.Join(result, err)
	}

	// 3. 完成待执行的保留策略与空间维护。
	for {
		more, err := s.maintain()
		if err != nil {
			return errors.Join(result, err)
		}
		if !more {
			break
		}
	}

	// 4. 全部收尾成功时标记存续步骤为中断，并记录追踪库正常关闭。
	if result != nil {
		return result
	}
	return s.commit(func(tx *gorm.DB, state *captureRow) error {
		if err := interrupt(tx, state); err != nil {
			return err
		}
		state.Clean = true
		return nil
	})
}

// interrupt 为每个存续步骤分配自己的更新序号，保留先前的观测时间。
func interrupt(tx *gorm.DB, state *captureRow) error {
	for _, entity := range []struct{ table, key string }{{"spans", "span_id"}, {"traces", "trace_id"}} {
		for {
			var ids []string
			if err := tx.Table(entity.table).Where(eq("status", Running)).Limit(batchCapacity).Pluck(entity.key, &ids).Error; err != nil {
				return err
			}
			for _, id := range ids {
				if err := tx.Table(entity.table).Where(eq(entity.key, id)).UpdateColumns(map[string]any{
					"status": Interrupted, "reason": "core_stopped", "ended_at": nil, "last_seq": state.next(),
				}).Error; err != nil {
					return err
				}
			}
			if len(ids) < batchCapacity {
				break
			}
		}
	}
	return nil
}
