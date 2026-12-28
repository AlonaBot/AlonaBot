// Package database 管理 Core 状态库的连接、目录锁、文件保护和事务。
//
// 状态库位于 <data_dir>/state.sqlite，实例锁位于 <data_dir>/core.lock。
// Unix 核对数据库及 WAL/SHM 的 0600 权限，Windows 为 data_dir 设置当前账号专用的可继承 DACL。
//
// # 包的组成
//
// [LockDirectory] 保护并锁定数据目录，[Open] 打开并核对连接，[Transaction] 提供共用事务入口。
package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/AlonaBot/AlonaBot/internal/shared/oslock"
	"github.com/libtnb/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	_ "modernc.org/sqlite" // 注册 "sqlite" 驱动
)

const (
	// LockFile 指定 data_dir 下的 Core 实例锁文件。
	LockFile = "core.lock"
	// StateFile 指定 data_dir 下的状态库文件。
	StateFile = "state.sqlite"
	// ColumnPluginID 指定各状态表共用的组件身份列。
	ColumnPluginID = "plugin_id"
)

var (
	// ErrDataDirLocked 表示同一 data_dir 已有另一个 Core 在运行。
	ErrDataDirLocked = errors.New("data_dir is locked by another Core")
	// ErrNotFound 表示记录不存在。
	ErrNotFound = errors.New("record not found")
	// ErrEmptyPluginID 表示状态操作缺少组件 ID。
	ErrEmptyPluginID = errors.New("plugin_id is required")
)

// 状态库连接设置，以回读 PRAGMA 时得到的值表示。
const (
	journalModeWAL    = "wal"
	synchronousFull   = 2
	foreignKeysOn     = 1
	busyTimeoutMillis = 5000
)

// pragmas 写在 DSN 中，驱动对每个新物理连接都会执行。
var pragmas = "_pragma=journal_mode(WAL)&_pragma=synchronous(FULL)&_pragma=foreign_keys(1)&_pragma=busy_timeout(" + strconv.Itoa(busyTimeoutMillis) + ")"

// LockDirectory 创建并保护状态目录，返回其绝对路径和已取得的 Core 实例锁。
// 调用方负责在连接关闭或打开失败后释放锁。
func LockDirectory(dataDir string) (string, *oslock.Lock, error) {
	// 1. 统一为绝对路径：预检使用的 file URI 只能表达绝对路径。
	dataDir, err := filepath.Abs(dataDir)
	if err != nil {
		return "", nil, fmt.Errorf("resolve data_dir: %w", err)
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return "", nil, fmt.Errorf("create data_dir: %w", err)
	}
	if err := protectStateDirectory(dataDir); err != nil {
		return "", nil, err
	}

	// 2. 先取 core.lock，确保同一 data_dir 只有一个 Core 打开状态库。
	lock, err := oslock.TryLock(filepath.Join(dataDir, LockFile))
	if errors.Is(err, oslock.ErrLocked) {
		return "", nil, fmt.Errorf("%w（%s）", ErrDataDirLocked, dataDir)
	} else if err != nil {
		return "", nil, err
	}
	return dataDir, lock, nil
}

// Open 打开绝对路径处的状态库并核对 PRAGMA，返回 GORM 句柄、其底层连接池和是否新建文件。
// 调用方持有目录锁，负责迁移、权限核对与关闭连接。
func Open(ctx context.Context, path string) (*gorm.DB, *sql.DB, bool, error) {
	// 1. 确认已有文件可读，首次打开时以仅当前账号可读写的权限创建。
	if strings.ContainsAny(path, "?#") {
		return nil, nil, false, fmt.Errorf("state database path %q contains ? or #", path)
	}
	_, statErr := os.Stat(path)
	fresh := errors.Is(statErr, os.ErrNotExist)
	if statErr != nil && !fresh {
		return nil, nil, false, fmt.Errorf("inspect state database: %w", statErr)
	}

	if !fresh {
		// 先只读预检，确认是 AlonaBot 状态库后再以可写方式打开：可写 DSN 在连接时就会执行
		// journal_mode(WAL) 等设置并改写文件头，不能在确认之前碰已有文件。
		if err := preflight(ctx, path); err != nil {
			return nil, nil, false, err
		}
	} else {
		// 主库先以仅当前账号可读写的权限创建，WAL/SHM 由 SQLite 继承保护。
		file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			return nil, nil, false, fmt.Errorf("create state database %q: %w", path, err)
		}
		if err := file.Close(); err != nil {
			return nil, nil, false, fmt.Errorf("close new state database %q: %w", path, err)
		}
	}

	// 2. 用单连接打开并回读实际生效的 PRAGMA。
	db, err := gorm.Open(sqlite.Open(path+"?"+pragmas), &gorm.Config{Logger: stateLogger{logger.Default.LogMode(logger.Silent)}})
	if err != nil {
		return nil, nil, false, err
	}
	connection, err := db.DB()
	if err != nil {
		return nil, nil, false, err
	}
	connection.SetMaxOpenConns(1)
	connection.SetMaxIdleConns(1)
	if err := verifyPragmas(ctx, db); err != nil {
		_ = connection.Close()
		return nil, nil, false, err
	}
	return db, connection, fresh, nil
}

// pragmaValues 记录状态库连接上实际生效的设置。
type pragmaValues struct {
	// JournalMode 应为 wal。
	JournalMode string
	// Synchronous 应为 2（FULL）。
	Synchronous int
	// ForeignKeys 应为 1（开启）。
	ForeignKeys int
	BusyTimeout int // 忙等待毫秒数，应为 5000
}

// readPragmas 回读实际生效的连接设置。
func readPragmas(ctx context.Context, db *gorm.DB) (pragmaValues, error) {
	var p pragmaValues
	err := errors.Join(
		db.WithContext(ctx).Raw("PRAGMA journal_mode").Scan(&p.JournalMode).Error,
		db.WithContext(ctx).Raw("PRAGMA synchronous").Scan(&p.Synchronous).Error,
		db.WithContext(ctx).Raw("PRAGMA foreign_keys").Scan(&p.ForeignKeys).Error,
		db.WithContext(ctx).Raw("PRAGMA busy_timeout").Scan(&p.BusyTimeout).Error,
	)
	return p, err
}

// verifyPragmas 核对连接实际采用的设置，失败时由调用方关闭连接。
func verifyPragmas(ctx context.Context, db *gorm.DB) error {
	p, err := readPragmas(ctx, db)
	if err != nil {
		return fmt.Errorf("state database is unreadable (possibly corrupted, will not be recreated): %w", err)
	}
	if want := (pragmaValues{journalModeWAL, synchronousFull, foreignKeysOn, busyTimeoutMillis}); p != want {
		return fmt.Errorf("state database connection settings not applied: got %+v, want %+v", p, want)
	}
	return nil
}

// preflight 以只读、无 PRAGMA 的方式打开已有状态库，确认含 schema_version 表且完整性检查通过。
func preflight(ctx context.Context, path string) error {
	p := filepath.ToSlash(path) // Open 接收绝对路径
	if !strings.HasPrefix(p, "/") {
		p = "/" + p // Windows 盘符路径 C:/... 需写成 file:///C:/...
	}
	uri := (&url.URL{Scheme: "file", Path: p, RawQuery: "mode=ro"}).String()
	db, err := sql.Open("sqlite", uri)
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	var n int
	err = db.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_master WHERE type='table' AND name='schema_version'").Scan(&n)
	if err != nil {
		return fmt.Errorf("state database is unreadable (possibly corrupted, will not be recreated): %w", err)
	}
	if n == 0 {
		return errors.New("state.sqlite exists but has no AlonaBot schema (empty file or another database); refusing to initialize it as empty")
	}
	var check string
	if err := db.QueryRowContext(ctx, "PRAGMA quick_check").Scan(&check); err != nil || check != "ok" {
		return fmt.Errorf("state database integrity check failed (%q, %v); will not be recreated", check, err)
	}
	return nil
}
