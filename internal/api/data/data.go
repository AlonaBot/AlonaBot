// Package data 提供组件数据库与文件管理入口。
package data

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/AlonaBot/AlonaBot/contracts/kv"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/api/internal/response"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
	"github.com/AlonaBot/AlonaBot/internal/core/state/database"
	"github.com/AlonaBot/AlonaBot/internal/shared/adminapi"
	"modernc.org/sqlite"
	sqlitecodes "modernc.org/sqlite/lib"
)

const (
	dataPageDefault = 50
	dataPageMaximum = 500
	dataBusyTimeout = "5000" // 单位毫秒。
)

// dataSelection 的路径与代次只在持有逐插件管理锁时使用。
type dataSelection struct {
	id               string
	database         string
	directory        string
	readonly         bool
	audit            []any  // 成功提交后记录定位信息，禁止放入取值或文件正文。
	beforeDataRename func() // 本地回归确定性复现检查与移动之间的文件变化。
}

type dataOperation func(*http.Request, *dataSelection) (any, error)

// Register 注册组件的数据文件、受管数据库、KV、导出和清理入口。
func (s *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET "+adminapi.Prefix+"/plugins/{id}/data/export", s.dataHandler(s.dataExport))
	mux.HandleFunc("POST "+adminapi.Prefix+"/plugins/{id}/data/clear", s.dataHandler(s.dataClear))

	mux.HandleFunc("GET "+adminapi.Prefix+"/plugins/{id}/data/files", s.dataHandler(s.dataFiles))
	for _, method := range []string{"GET", "PUT"} {
		mux.HandleFunc(method+" "+adminapi.Prefix+"/plugins/{id}/data/files/content", s.dataHandler(s.dataContent))
	}
	for _, action := range []string{"mkdir", "rename", "delete"} {
		mux.HandleFunc("POST "+adminapi.Prefix+"/plugins/{id}/data/files/"+action, s.dataHandler(s.dataFileAction))
	}

	mux.HandleFunc("GET "+adminapi.Prefix+"/plugins/{id}/data/kv", s.dataHandler(s.dataKVList))
	for _, method := range []string{"GET", "PUT", "DELETE"} {
		mux.HandleFunc(method+" "+adminapi.Prefix+"/plugins/{id}/data/kv/{key...}", s.dataHandler(s.dataKV))
	}

	mux.HandleFunc("GET "+adminapi.Prefix+"/plugins/{id}/data/tables", s.dataHandler(s.dataTables))
	for _, method := range []string{"GET", "POST"} {
		mux.HandleFunc(method+" "+adminapi.Prefix+"/plugins/{id}/data/tables/{table}/rows", s.dataHandler(s.dataRows))
	}
	for _, method := range []string{"PATCH", "DELETE"} {
		mux.HandleFunc(method+" "+adminapi.Prefix+"/plugins/{id}/data/tables/{table}/rows/{rowid}", s.dataHandler(s.dataRows))
	}
}

// dataHandler 在生命周期锁内选取代次并执行数据操作，已生成的临时归档在锁外发送。
func (s *Handler) dataHandler(operation dataOperation) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// 选路径、访问文件和提交事务共用生命周期锁，避免代次被中途替换或回收。
		unlock := s.Locks.Lock(r.PathValue("id"))
		release := s.Store.Component.LockPlugin(r.PathValue("id"))
		unlockData := sync.OnceFunc(func() {
			release()
			unlock()
		})
		defer unlockData()

		selected, err := s.selectData(r)
		var result any
		if err == nil {
			result, err = operation(r, selected)
		}
		if err == nil && len(selected.audit) != 0 {
			slog.Info(fmt.Sprintf("Admin changed data for %s via %s", selected.id, r.Pattern), selected.audit...)
		}
		if download, ok := result.(*dataDownload); ok {
			if err == nil {
				if download.cleanup != nil {
					unlockData()
				}
				download.serve(w, r)
				return
			}
			err = errors.Join(err, download.file.Close())
			if download.cleanup != nil {
				err = errors.Join(err, download.cleanup())
			}
		}
		response.Respond(w, result, dataFailure(err))
	}
}

// selectData 解析目标组件与代次，返回受管库及普通数据文件的访问范围。
func (s *Handler) selectData(r *http.Request) (*dataSelection, error) {
	id := r.PathValue("id")
	in, err := s.Store.Component.GetInstall(r.Context(), id)
	if err != nil {
		return nil, err
	}
	if in.Uninstalled {
		return nil, database.ErrNotFound
	}

	// 1. 从请求解析代次，缺省时使用 Active；其他代次须仍在保留列表内。
	active, err := s.Store.Component.Active(r.Context(), id)
	if err != nil {
		return nil, err
	}
	retained, err := s.Store.Component.Retained(r.Context(), id)
	if err != nil {
		return nil, err
	}
	generation := r.URL.Query().Get("generation")
	if generation == "" {
		generation = active
	}
	if generation != "" && generation != active && !slices.Contains(retained, generation) {
		return nil, database.ErrNotFound
	}

	// 2. 返回组件的数据目录，并按代次设置受管数据库路径和写入许可。
	selected := &dataSelection{id: id, readonly: generation != active, directory: filepath.Join(filepath.Dir(s.PackageDir), "plugin_data", id)}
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

// dataPage 解析数据查询的偏移量和页长，省略时使用 API 缺省值。
func dataPage(query url.Values) (offset, limit int, err error) {
	limit = dataPageDefault
	for _, name := range []string{"offset", "limit"} {
		raw := query.Get(name)
		if raw == "" {
			continue
		}
		value, e := strconv.Atoi(raw)
		if e != nil || value < 0 || (name == "limit" && value == 0) {
			return 0, 0, problem.Invalid("invalid " + name)
		}
		if name == "offset" {
			offset = value
		} else {
			limit = min(value, dataPageMaximum)
		}
	}
	return offset, limit, nil
}

// dataDatabase 按选定代次的读写权限打开已存在的 SQLite 库，由调用方关闭。
func dataDatabase(ctx context.Context, selected *dataSelection, write bool) (*sql.DB, error) {
	if selected.database == "" {
		return nil, database.ErrNotFound
	}
	mode := "rw"
	if selected.readonly {
		mode = "ro"
	}
	path := filepath.ToSlash(selected.database)
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	query := url.Values{"mode": {mode}, "_pragma": {"synchronous(FULL)", "foreign_keys(ON)", "busy_timeout(" + dataBusyTimeout + ")"}}
	if write {
		query.Set("_txlock", "immediate")
	}
	if !selected.readonly {
		query.Add("_pragma", "journal_mode(WAL)")
	}
	db, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: path, RawQuery: query.Encode()}).String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := db.PingContext(ctx); err != nil {
		return nil, errors.Join(err, db.Close())
	}
	return db, nil
}

// dataTransaction 在指定代次的 SQLite 事务中执行操作，失败时回滚并保留资源清理错误。
func dataTransaction(r *http.Request, selected *dataSelection, write bool, operation func(*sql.Tx) (any, error)) (result any, err error) {
	if write && selected.readonly {
		return nil, problem.Denied("retained generation is read-only")
	}
	// mode=rw/ro 阻止 SQLite 将缺失的受管库创建为空库。
	if selected.database == "" {
		return nil, database.ErrNotFound
	}
	if _, err := os.Stat(selected.database); err != nil {
		return nil, err
	}
	db, err := dataDatabase(r.Context(), selected, write)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	tx, err := db.BeginTx(r.Context(), &sql.TxOptions{ReadOnly: !write})
	if err != nil {
		return nil, err
	}
	result, err = operation(tx)
	if err != nil {
		return nil, errors.Join(err, tx.Rollback())
	}
	return result, tx.Commit()
}

// dataExport 先生成完整导出文件，再将归档的读取与清理所有权交给下载响应。
func (s *Handler) dataExport(r *http.Request, selected *dataSelection) (result any, err error) {
	// 1. 所有收集和压缩先完成到临时文件，故障时仍可返回原始错误。
	directory, err := os.MkdirTemp("", "alonabot-data-")
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, os.RemoveAll(directory))
		}
	}()
	if selected.database == "" {
		return nil, database.ErrNotFound
	}
	var snapshot string // 组件没有创建数据库时留空，只导出数据文件。
	if _, err := os.Stat(selected.database); err == nil {
		snapshot = filepath.Join(directory, "db.sqlite")
		if err := dataBackup(r, selected, snapshot); err != nil {
			return nil, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	root, err := dataFilesRoot(selected)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, root.Close()) }()
	file, err := os.OpenFile(filepath.Join(directory, "data.zip"), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := dataArchive(r.Context(), root, snapshot, file); err != nil {
		return nil, errors.Join(err, file.Close())
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return nil, errors.Join(err, file.Close())
	}

	// 2. 响应持有已完成的归档句柄，发送结束后释放临时目录。
	return &dataDownload{file: file, name: selected.id + "-data.zip", mediaType: "application/zip", cleanup: func() error { return os.RemoveAll(directory) }}, nil
}

// dataBackup 通过 SQLite Backup 将选定的受管数据库复制到导出路径，调用方确认源数据库存在。
func dataBackup(r *http.Request, selected *dataSelection, destination string) (err error) {
	// 1. 取得只读事务及其物理连接。
	db, err := dataDatabase(r.Context(), selected, false)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	connection, err := db.Conn(r.Context())
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, connection.Close()) }()

	tx, err := connection.BeginTx(r.Context(), &sql.TxOptions{ReadOnly: true})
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
	if err := tx.QueryRowContext(r.Context(), "SELECT count(*) FROM sqlite_schema").Scan(&schemaCount); err != nil {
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

// dataClear 核对危险操作确认后清理选定组件的数据，按现有顺序处理数据库和文件。
func (s *Handler) dataClear(r *http.Request, selected *dataSelection) (any, error) {
	var request struct {
		Confirm bool `json:"confirm"`
	}
	if err := response.Decode(r, &request); err != nil {
		return nil, err
	}
	if !request.Confirm {
		return nil, problem.Invalid("confirm=true is required")
	}

	// 1. 业务行和 KV 同一事务提交；延迟外键检查允许先删父表再删子表。
	_, err := dataTransaction(r, selected, true, func(tx *sql.Tx) (any, error) {
		if _, err := tx.ExecContext(r.Context(), "PRAGMA defer_foreign_keys=ON"); err != nil {
			return nil, err
		}
		tables, err := dataSchema(r, tx, false, "")
		if err != nil {
			return nil, err
		}
		var targets []string
		for _, table := range tables {
			if !table.Writable && table.Name != kv.Table {
				continue
			}
			if _, err := tx.ExecContext(r.Context(), "DELETE FROM "+dataQuote(table.Name)); err != nil {
				return nil, err
			}
			targets = append(targets, table.Name)
		}
		// 删除触发器可能重新填充此前清空的表，提交前核对整个清空集合。
		for _, name := range targets {
			var remaining bool
			if err := tx.QueryRowContext(r.Context(), "SELECT EXISTS(SELECT 1 FROM "+dataQuote(name)+")").Scan(&remaining); err != nil {
				return nil, err
			}
			if remaining {
				return nil, fmt.Errorf("clear left rows in table %q", name)
			}
		}
		return nil, nil
	})
	if err != nil {
		return nil, err
	}

	// 2. 文件清理失败时，数据库事务已提交，审计记录需区分部分完成。
	root, err := dataFilesRoot(selected)
	if err == nil {
		err = errors.Join(dataClearFiles(root), root.Close())
	}
	if err != nil {
		slog.Warn(fmt.Sprintf("Admin cleared database rows for %s but file cleanup failed: %v", selected.id, err), "plugin_id", selected.id, "operation", "clear", "error", err)
		return nil, err
	}
	slog.Info(fmt.Sprintf("Admin cleared database rows and files for %s", selected.id), "plugin_id", selected.id, "operation", "clear")
	return struct{}{}, nil
}
