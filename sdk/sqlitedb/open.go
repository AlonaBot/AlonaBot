// Package sqlitedb exposes managed SQLite through database/sql.
//
// [Open] returns the current session's connection. The SDK closes it at shutdown
// or if preparation fails. [OpenFile] opens an independent database owned by the caller.
// Both use a single connection with WAL, FULL synchronization, foreign keys and a five-second busy timeout.
// [Migrate] registers a self-managed migration. [Migrations] registers versioned steps.
package sqlitedb

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/AlonaBot/AlonaBot/contracts/kv"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/sdk/internal/dbhook"
	_ "modernc.org/sqlite" // 注册 database/sql 驱动，GORM 保持按需链接。
)

// ErrNoDatabase 表示当前插件未配置受管数据库。
var ErrNoDatabase = errors.New("this plugin has no database")

// 受管连接固定使用以下 PRAGMA 值，并在打开连接时回读核对。
const (
	journalModeWAL    = "wal"
	synchronousFull   = 2
	foreignKeysOn     = 1
	busyTimeoutMillis = 5000
)

// sqlitePragmas 随 DSN 应用到每个新物理连接，连接被替换后设置仍然生效。
var sqlitePragmas = "_pragma=journal_mode(WAL)&_pragma=synchronous(FULL)&_pragma=foreign_keys(1)&_pragma=busy_timeout(" + strconv.Itoa(busyTimeoutMillis) + ")"

// sqliteTimeParameters 保留原 libtnb DSN 的时间语义，使共享连接上的 GORM 时间可供 SQLite 时间函数使用。
const sqliteTimeParameters = "_texttotime=1&_inttotime=1&_time_format=sqlite"

// Open 返回 ctx 所属 Session 的受管连接，同一 Session 重复调用复用同一个 *sql.DB。
// 同进程后台调用传入生命周期 ctx 或其派生 ctx；独立进程可使用默认 Session。
// 迁移阶段开始前及 Session 停止后返回 FAILED_PRECONDITION；无数据库时返回 ErrNoDatabase。
// 只有 first_install 允许创建文件；连接由 SDK 关闭，调用方须保持它打开。
// 事务回调须使用传入的 tx，在事务内等待此单连接池的独立查询会自锁。
func Open(ctx context.Context) (*sql.DB, error) {
	return dbhook.Connection(ctx, func(ctx context.Context, descriptor *pb.DatabaseDescriptor) (*sql.DB, error) {
		switch descriptor.GetBackend() {
		case pb.DatabaseBackend_DATABASE_BACKEND_NONE:
			return nil, ErrNoDatabase
		case pb.DatabaseBackend_DATABASE_BACKEND_SQLITE:
			db, err := openFile(ctx, descriptor.GetSqlitePath(), descriptor.GetActivationReason() == pb.ActivationReason_ACTIVATION_REASON_FIRST_INSTALL)
			if err != nil {
				return nil, err
			}
			if _, err := db.ExecContext(ctx, kv.Schema); err != nil {
				return nil, errors.Join(fmt.Errorf("initialize reserved KV table: %w", err), db.Close())
			}
			return db, nil
		default:
			return nil, &validate.Error{Code: pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, Message: "invalid plugin database backend"}
		}
	})
}

// OpenFile 打开 path 处的 SQLite，文件缺失时创建；返回连接由调用方关闭。
// 连接采用单连接、WAL、FULL、外键和 5000ms 忙等待，并回读核对实际值。
// 事务回调须使用传入的 tx，在事务内等待此单连接池的独立查询会自锁。
func OpenFile(ctx context.Context, path string) (*sql.DB, error) {
	return openFile(ctx, path, true)
}

// openFile 打开或按许可创建 SQLite 文件，校验连接设置，失败时关闭已打开的数据库。
func openFile(ctx context.Context, path string, create bool) (*sql.DB, error) {
	// 1. 将文件路径编码为 URI，mode=rw 在 SQLite 打开时阻止丢失文件被重新创建。
	if path == "" || strings.ContainsAny(path, "?#") {
		return nil, fmt.Errorf("SQLite path %q is empty or contains ? or #", path)
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	p := filepath.ToSlash(absolute)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p // Windows 盘符需写为 file:///C:/...，与 Core 状态库相同。
	}
	query := sqlitePragmas + "&" + sqliteTimeParameters
	if !create {
		query += "&mode=rw"
	}
	dsn := (&url.URL{Scheme: "file", Path: p, RawQuery: query}).String()
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}

	// 2. 限制物理连接数并回读；查询会实际打开连接，失败时保留原始错误与关闭错误。
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	if err := checkPragmas(ctx, db); err != nil {
		return nil, errors.Join(err, db.Close())
	}
	return db, nil
}

// pragmaValues records the effective settings of a managed SQLite connection.
type pragmaValues struct {
	JournalMode string // wal
	Synchronous int    // 2 selects FULL synchronization.
	ForeignKeys int    // 1 enables foreign keys.
	BusyTimeout int    // Milliseconds to wait for a lock.
}

// readPragmas reads the effective settings and returns all query errors.
func readPragmas(ctx context.Context, db *sql.DB) (pragmaValues, error) {
	var values pragmaValues
	err := errors.Join(
		db.QueryRowContext(ctx, "PRAGMA journal_mode").Scan(&values.JournalMode),
		db.QueryRowContext(ctx, "PRAGMA synchronous").Scan(&values.Synchronous),
		db.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&values.ForeignKeys),
		db.QueryRowContext(ctx, "PRAGMA busy_timeout").Scan(&values.BusyTimeout),
	)
	return values, err
}

// checkPragmas 核对已生效的 SQLite 设置和受管数据库要求是否一致。
func checkPragmas(ctx context.Context, db *sql.DB) error {
	values, err := readPragmas(ctx, db)
	if err != nil {
		return err
	}
	want := pragmaValues{JournalMode: journalModeWAL, Synchronous: synchronousFull, ForeignKeys: foreignKeysOn, BusyTimeout: busyTimeoutMillis}
	if values != want {
		return fmt.Errorf("SQLite settings not applied: got %+v, want %+v", values, want)
	}
	return nil
}
