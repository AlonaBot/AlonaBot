// Package plugindata 提供组件受管 SQLite 数据库、KV 存储与数据文件的领域操作。
//
// 包的组成：[Service] 在逐插件生命周期锁内选择代次并执行表记录、KV、文件、导出与清理操作，
// [Target] 指定目标组件与可选代次，[Download] 将文件或导出归档句柄交接给调用方流式发送。
package plugindata

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/AlonaBot/AlonaBot/contracts/kv"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/component/catalog"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
	"github.com/AlonaBot/AlonaBot/internal/core/state/database"
	"github.com/AlonaBot/AlonaBot/internal/shared/concurrent"
	"modernc.org/sqlite"
	sqlitecodes "modernc.org/sqlite/lib"
)

const (
	// DefaultPageSize 是表行与 KV 列表查询省略页长时使用的默认值。
	DefaultPageSize = 50
	// MaxPageSize 是表行与 KV 列表查询允许的单页最大条目数。
	MaxPageSize = 500

	busyTimeoutMS = "5000" // 单位毫秒。
)

// Service 在组件锁内定位指定代次的受管数据库和数据文件。
type Service struct {
	Locks      *concurrent.KeyedLock[string]
	PackageDir string
	Catalog    *catalog.Reader
	Store      *state.Store

	beforeRename func() // 本地回归确定性复现检查与移动之间的文件变化。
}

// Target 指定受管数据的目标组件与可选代次；Generation 为空时指向当前激活代次。
type Target struct {
	PluginID   string
	Generation string
}

// Page 指定表行或 KV 列表查询的分页参数。
type Page struct {
	Offset int
	Limit  int // 为 0 时使用 DefaultPageSize，超过 MaxPageSize 时截断到上限。
}

// Download 持有可供调用方流式发送的数据文件或导出归档。
// 调用方必须在发送结束或放弃发送后调用 Close，以关闭文件、清理临时归档并释放持有的组件锁。
type Download struct {
	File      *os.File
	Name      string
	MediaType string
	cleanup   func() error // 导出临时资源在响应结束后删除。
	release   func()       // 直接读取数据文件时延迟到响应结束后释放组件锁。
}

// Close 关闭文件句柄、清理临时归档并释放尚未归还的组件锁。
func (d *Download) Close() error {
	var err error
	if d.File != nil {
		err = d.File.Close()
	}
	if d.cleanup != nil {
		err = errors.Join(err, d.cleanup())
	}
	if d.release != nil {
		d.release()
	}
	return err
}

// selection 的路径与代次只在持有逐插件管理锁时使用。
type selection struct {
	id           string
	database     string
	directory    string
	readonly     bool
	audit        []any  // 成功提交后记录定位信息，禁止放入取值或文件正文。
	beforeRename func() // 本地回归确定性复现检查与移动之间的文件变化。
}

// lock 获取目标组件的内存与状态库互斥锁，返回幂等的释放函数。
func (s *Service) lock(pluginID string) func() {
	unlock := s.Locks.Lock(pluginID)
	release := s.Store.Component.LockPlugin(pluginID)
	return sync.OnceFunc(func() {
		release()
		unlock()
	})
}

// withSelection 在组件生命周期锁内选取代次并执行操作，成功后输出审计日志，失败时转换存储错误。
func (s *Service) withSelection(ctx context.Context, target Target, operation string, run func(*selection) error) error {
	unlock := s.lock(target.PluginID)
	defer unlock()

	selected, err := s.selectData(ctx, target)
	if err == nil {
		err = run(selected)
	}
	if err == nil && len(selected.audit) != 0 {
		slog.Info(fmt.Sprintf("Admin changed data for %s via %s", selected.id, operation), selected.audit...)
	}
	return dataFailure(err)
}

// selectData 解析目标组件与代次，返回受管库及普通数据文件的访问范围。
func (s *Service) selectData(ctx context.Context, target Target) (*selection, error) {
	id := target.PluginID
	in, err := s.Store.Component.GetInstall(ctx, id)
	if err != nil {
		return nil, err
	}
	if in.Uninstalled {
		return nil, database.ErrNotFound
	}

	// 1. 解析代次，缺省时使用 Active；其他代次须仍在保留列表内。
	active, err := s.Store.Component.Active(ctx, id)
	if err != nil {
		return nil, err
	}
	retained, err := s.Store.Component.Retained(ctx, id)
	if err != nil {
		return nil, err
	}
	generation := target.Generation
	if generation == "" {
		generation = active
	}
	if generation != "" && generation != active && !slices.Contains(retained, generation) {
		return nil, database.ErrNotFound
	}

	// 2. 返回组件的数据目录，并按代次设置受管数据库路径和写入许可。
	selected := &selection{
		id:           id,
		readonly:     generation != active,
		directory:    filepath.Join(filepath.Dir(s.PackageDir), "plugin_data", id),
		beforeRename: s.beforeRename,
	}
	if generation != "" {
		selected.database = s.Catalog.GenerationDatabase(in, generation)
	}
	return selected, nil
}

// dataFailure 将存储错误转换为管理 API 错误，保留其他错误供统一响应。
func dataFailure(err error) error {
	if err == nil {
		return nil
	}
	var sqliteError *sqlite.Error
	if errors.As(err, &sqliteError) {
		switch sqliteError.Code() & 0xff {
		case sqlitecodes.SQLITE_BUSY, sqlitecodes.SQLITE_LOCKED:
			return &validate.Error{Code: pb.ErrorCode_ERROR_CODE_ALREADY_EXISTS, Message: err.Error()}
		case sqlitecodes.SQLITE_CONSTRAINT:
			return problem.Invalid(err.Error())
		}
	}
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, sql.ErrNoRows) {
		return &validate.Error{Code: pb.ErrorCode_ERROR_CODE_NOT_FOUND, Message: err.Error()}
	}
	if errors.Is(err, os.ErrExist) {
		return &validate.Error{Code: pb.ErrorCode_ERROR_CODE_ALREADY_EXISTS, Message: err.Error()}
	}
	return err
}

// normalizePage 校验并规整分页参数，零页长使用 DefaultPageSize，超出 MaxPageSize 时截断。
func normalizePage(page Page) (offset, limit int, err error) {
	if page.Offset < 0 {
		return 0, 0, problem.Invalid("invalid offset")
	}
	if page.Limit < 0 {
		return 0, 0, problem.Invalid("invalid limit")
	}
	limit = page.Limit
	if limit == 0 {
		limit = DefaultPageSize
	} else {
		limit = min(limit, MaxPageSize)
	}
	return page.Offset, limit, nil
}

// openDatabase 按选定代次的读写权限打开已存在的 SQLite 库，由调用方关闭。
func openDatabase(ctx context.Context, selected *selection, write bool) (*sql.DB, error) {
	if selected.database == "" {
		return nil, database.ErrNotFound
	}
	mode := "rw"
	if selected.readonly {
		mode = "ro"
	}
	filePath := filepath.ToSlash(selected.database)
	if !strings.HasPrefix(filePath, "/") {
		filePath = "/" + filePath
	}
	query := url.Values{"mode": {mode}, "_pragma": {"synchronous(FULL)", "foreign_keys(ON)", "busy_timeout(" + busyTimeoutMS + ")"}}
	if write {
		query.Set("_txlock", "immediate")
	}
	if !selected.readonly {
		query.Add("_pragma", "journal_mode(WAL)")
	}
	db, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: filePath, RawQuery: query.Encode()}).String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := db.PingContext(ctx); err != nil {
		return nil, errors.Join(err, db.Close())
	}
	return db, nil
}

// runTransaction 在指定代次的 SQLite 事务中执行操作，失败时回滚并保留资源清理错误。
func runTransaction(ctx context.Context, selected *selection, write bool, run func(*sql.Tx) error) (err error) {
	if write && selected.readonly {
		return problem.Denied("retained generation is read-only")
	}
	// mode=rw/ro 阻止 SQLite 将缺失的受管库创建为空库。
	if selected.database == "" {
		return database.ErrNotFound
	}
	if _, err := os.Stat(selected.database); err != nil {
		return err
	}
	db, err := openDatabase(ctx, selected, write)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: !write})
	if err != nil {
		return err
	}
	if err := run(tx); err != nil {
		return errors.Join(err, tx.Rollback())
	}
	return tx.Commit()
}

// Export 在组件锁内生成完整的 ZIP 导出归档，返回后立即释放组件锁，将归档与临时目录所有权交给调用方。
func (s *Service) Export(ctx context.Context, target Target) (download *Download, err error) {
	unlock := s.lock(target.PluginID)
	defer unlock()

	selected, err := s.selectData(ctx, target)
	if err != nil {
		return nil, dataFailure(err)
	}
	if selected.database == "" {
		return nil, dataFailure(database.ErrNotFound)
	}

	// 1. 所有收集和压缩先完成到临时文件，故障时仍可返回原始错误。
	directory, err := os.MkdirTemp("", "alonabot-data-")
	if err != nil {
		return nil, dataFailure(err)
	}
	defer func() {
		if err != nil {
			if download != nil {
				err = errors.Join(err, download.File.Close())
				download = nil
			}
			err = dataFailure(errors.Join(err, os.RemoveAll(directory)))
		}
	}()

	var snapshot string // 组件没有创建数据库时留空，只导出数据文件。
	if _, err := os.Stat(selected.database); err == nil {
		snapshot = filepath.Join(directory, "db.sqlite")
		if err := backupDatabase(ctx, selected, snapshot); err != nil {
			return nil, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	root, err := filesRoot(selected)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, root.Close()) }()
	file, err := os.OpenFile(filepath.Join(directory, "data.zip"), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := archiveData(ctx, root, snapshot, file); err != nil {
		return nil, errors.Join(err, file.Close())
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return nil, errors.Join(err, file.Close())
	}

	// 2. 返回已完成的归档句柄，发送结束后由调用方释放临时目录。
	return &Download{
		File:      file,
		Name:      selected.id + "-data.zip",
		MediaType: "application/zip",
		cleanup:   func() error { return os.RemoveAll(directory) },
	}, nil
}

// backupDatabase 通过 SQLite Backup 将选定的受管数据库复制到导出路径，调用方确认源数据库存在。
func backupDatabase(ctx context.Context, selected *selection, destination string) (err error) {
	// 1. 取得只读事务及其物理连接。
	db, err := openDatabase(ctx, selected, false)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	connection, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, connection.Close()) }()

	tx, err := connection.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	defer func() {
		if rollback := tx.Rollback(); !errors.Is(rollback, sql.ErrTxDone) {
			err = errors.Join(err, rollback)
		}
	}()

	// 2. 在该物理连接上执行一次查询，先固定备份要读取的事务快照。
	var schemaCount int
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_schema").Scan(&schemaCount); err != nil {
		return err
	}

	// 3. 创建独占的导出文件后，在保持源快照的连接上完成 SQLite Backup，再提交读事务。
	temporary, err := os.OpenFile(destination, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}

	err = connection.Raw(func(driverConnection any) error {
		destinationPath := filepath.ToSlash(destination)
		if !strings.HasPrefix(destinationPath, "/") {
			destinationPath = "/" + destinationPath
		}
		backup, err := driverConnection.(interface {
			NewBackup(string) (*sqlite.Backup, error)
		}).NewBackup((&url.URL{Scheme: "file", Path: destinationPath, RawQuery: "mode=rw"}).String())
		if err != nil {
			return err
		}
		_, stepErr := backup.Step(-1)
		return errors.Join(stepErr, backup.Finish())
	})
	if err != nil {
		return err
	}
	return tx.Commit()
}

// Clear 核对危险操作确认后清理选定组件的数据，按既有顺序先后清理数据库行和普通文件。
func (s *Service) Clear(ctx context.Context, target Target, confirm bool) error {
	return s.withSelection(ctx, target, "clear", func(selected *selection) error {
		if !confirm {
			return problem.Invalid("confirm=true is required")
		}

		// 1. 业务行和 KV 同一事务提交；延迟外键检查允许先删父表再删子表。
		err := runTransaction(ctx, selected, true, func(tx *sql.Tx) error {
			if _, err := tx.ExecContext(ctx, "PRAGMA defer_foreign_keys=ON"); err != nil {
				return err
			}
			tables, err := readSchema(ctx, tx, false, "")
			if err != nil {
				return err
			}
			var targets []string
			for _, table := range tables {
				if !table.Writable && table.Name != kv.Table {
					continue
				}
				if _, err := tx.ExecContext(ctx, "DELETE FROM "+quoteIdentifier(table.Name)); err != nil {
					return err
				}
				targets = append(targets, table.Name)
			}
			// 删除触发器可能重新填充此前清空的表，提交前核对整个清空集合。
			for _, name := range targets {
				var remaining bool
				if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM "+quoteIdentifier(name)+")").Scan(&remaining); err != nil {
					return err
				}
				if remaining {
					return fmt.Errorf("clear left rows in table %q", name)
				}
			}
			return nil
		})
		if err != nil {
			return err
		}

		// 2. 文件清理失败时，数据库事务已提交，审计记录需区分部分完成。
		root, err := filesRoot(selected)
		if err == nil {
			err = errors.Join(clearFiles(root), root.Close())
		}
		if err != nil {
			slog.Warn(fmt.Sprintf("Admin cleared database rows for %s but file cleanup failed: %v", selected.id, err), "plugin_id", selected.id, "operation", "clear", "error", err)
			return err
		}
		slog.Info(fmt.Sprintf("Admin cleared database rows and files for %s", selected.id), "plugin_id", selected.id, "operation", "clear")
		return nil
	})
}
