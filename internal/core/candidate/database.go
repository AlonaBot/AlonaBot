// Package candidate 准备独立的受管 SQLite 候选资源。
//
// 调用方持有插件操作锁，并在复制前确认旧进程树退出；PrepareDatabase 暂持
// runtime.lock，返回前释放，随后由 SDK 取锁打开候选。
//
// Journal 在创建代次和准备 Session 前调用 [PrepareDatabase]，把取得的路径写入 Bootstrap。
// 提交前失败时，Journal 确认候选进程退出后调用 [Discard]，再按原启用状态恢复旧代次。
// Active 切换和 Session 激活由 Journal 编排。
package candidate

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/shared/oslock"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
	"modernc.org/sqlite"
)

const (
	// GenerationsDirectory 保存组件各代次的受管 SQLite。
	GenerationsDirectory = "generations"
	// RetainedManifestFile 保存保留代次对应的程序包清单，供重装时核对迁移许可。
	RetainedManifestFile = "package-manifest.yaml"
	databaseFile         = "db.sqlite"
	temporaryPattern     = ".db-*.sqlite"
	integrityOK          = "ok"
)

// DatabasePath 定位组件指定代次的受管 SQLite 文件。
func DatabasePath(pluginDir, generation string) string {
	return filepath.Join(pluginDir, GenerationsDirectory, generation, databaseFile)
}

// Request 指定插件身份、启动原因及候选的源代次和目标代次。
type Request struct {
	PluginID       string
	PluginDir      string              // <plugins>/<id> 的绝对路径，目录由调用方准备
	Reason         pb.ActivationReason // 支持 FIRST_INSTALL、RELOAD、UPDATE、ROLLBACK、RESUME
	FromGeneration string              // Active 或保留代次；FIRST_INSTALL 或来源代次没有数据库时为空
	NewGeneration  string              // RESUME 时等于 FromGeneration
}

// Prepared 交接候选身份与受管数据库路径，供 Bootstrap 及失败清理使用。
type Prepared struct {
	PluginID     string
	Generation   string
	DatabasePath string // 绝对路径，写入 Bootstrap 的 sqlite_path
}

// PrepareDatabase 在 runtime.lock 内准备 SQLite。FromGeneration 为空时创建空库，否则重载和更新复制 Active，
// 回退复制保留代次，恢复复用 Active 路径。来源代次的数据库文件缺失时返回错误。失败时仅清理本次新建的目录，
// 若清理也失败则随错误交还该目录的所有权。
func PrepareDatabase(ctx context.Context, req Request) (prepared *Prepared, err error) {
	switch req.Reason {
	case pb.ActivationReason_ACTIVATION_REASON_FIRST_INSTALL,
		pb.ActivationReason_ACTIVATION_REASON_RELOAD,
		pb.ActivationReason_ACTIVATION_REASON_UPDATE,
		pb.ActivationReason_ACTIVATION_REASON_ROLLBACK,
		pb.ActivationReason_ACTIVATION_REASON_RESUME:
	default:
		return nil, &validate.Error{Code: pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, Message: "unsupported activation reason"}
	}
	if !filepath.IsAbs(req.PluginDir) || !generationName(req.NewGeneration) {
		return nil, &validate.Error{Code: pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, Message: "absolute plugin directory and generation name are required"}
	}
	if req.Reason == pb.ActivationReason_ACTIVATION_REASON_FIRST_INSTALL {
		if req.FromGeneration != "" {
			return nil, &validate.Error{Code: pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, Message: "first install must not have a source generation"}
		}
	} else if req.FromGeneration != "" && !generationName(req.FromGeneration) || (req.Reason == pb.ActivationReason_ACTIVATION_REASON_RESUME && req.NewGeneration != req.FromGeneration) {
		return nil, &validate.Error{Code: pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, Message: "invalid source generation or resume generation mismatch"}
	}

	// 1. 先取跨代次进程锁，确保目录和数据库操作不会与旧 SDK 重叠。
	lock, err := oslock.TryLock(filepath.Join(req.PluginDir, wire.RuntimeLockFile))
	if errors.Is(err, oslock.ErrLocked) {
		return nil, &validate.Error{Code: pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, Message: "plugin process still holds runtime.lock"}
	}
	if err != nil {
		return nil, err
	}
	var owned *Prepared
	defer func() {
		if releaseErr := lock.Unlock(); releaseErr != nil {
			err = errors.Join(err, releaseErr)
		}
		if err != nil {
			prepared = nil
			if owned != nil {
				if cleanupErr := os.RemoveAll(filepath.Dir(owned.DatabasePath)); cleanupErr != nil {
					err = errors.Join(err, cleanupErr)
					prepared = owned
				}
			}
		}
	}()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	prepared = &Prepared{PluginID: req.PluginID, Generation: req.NewGeneration, DatabasePath: DatabasePath(req.PluginDir, req.NewGeneration)}
	if req.Reason == pb.ActivationReason_ACTIVATION_REASON_RESUME {
		return prepared, nil
	}

	// 2. 独占创建目标目录，既有候选保持原样。
	directory := filepath.Dir(prepared.DatabasePath)
	if err := os.MkdirAll(filepath.Dir(directory), 0o700); err != nil {
		return nil, err
	}
	if err := os.Mkdir(directory, 0o700); err != nil {
		if errors.Is(err, os.ErrExist) {
			return nil, &validate.Error{Code: pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, Message: "candidate directory already exists"}
		}
		return nil, err
	}
	owned = prepared
	if req.FromGeneration == "" {
		// SDK 可以延迟打开数据库；提交仍需引用本次准备的独立文件。
		file, err := os.OpenFile(prepared.DatabasePath, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
		if err != nil {
			return nil, err
		}
		return prepared, file.Close()
	}

	// 3. 先备份并校验临时库，完整落盘后才发布 db.sqlite。
	temporary, err := os.CreateTemp(directory, temporaryPattern)
	if err != nil {
		return nil, err
	}
	temporaryPath := temporary.Name()
	if err := temporary.Close(); err != nil {
		return nil, err
	}
	source := DatabasePath(req.PluginDir, req.FromGeneration)
	if err := backupDatabase(ctx, source, temporaryPath); err != nil {
		return nil, err
	}
	if err := checkIntegrity(ctx, temporaryPath); err != nil {
		return nil, err
	}
	if err := syncFile(temporaryPath); err != nil {
		return nil, err
	}
	if err := publishDatabase(temporaryPath, prepared.DatabasePath); err != nil {
		return nil, err
	}
	return prepared, nil
}

// generationName 限定文件系统路径段，防止候选清理越过代次目录。
func generationName(name string) bool {
	return name != "" && name != "." && name != ".." && filepath.Base(name) == name
}

// backupDatabase 使用 SQLite Backup 将源数据库复制到候选路径，并保留关闭错误。
func backupDatabase(ctx context.Context, source, destination string) (err error) {
	// 1. 持有源库物理连接，为 SQLite Backup 提供独占的驱动连接。
	db, err := sql.Open("sqlite", databaseURI(source))
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := db.Close(); closeErr != nil {
			err = errors.Join(err, closeErr)
		}
	}()

	connection, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := connection.Close(); closeErr != nil {
			err = errors.Join(err, closeErr)
		}
	}()

	// 2. 将源库完整复制到候选路径，完成备份并保留复制与收尾错误。
	return connection.Raw(func(driverConnection any) error {
		// 驱动固定为 modernc；Raw 保持物理连接独占，直到备份结束。
		backup, err := driverConnection.(interface {
			NewBackup(string) (*sqlite.Backup, error)
		}).NewBackup(databaseURI(destination))
		if err != nil {
			return err
		}

		_, stepErr := backup.Step(-1)
		finishErr := backup.Finish()
		if stepErr != nil {
			if finishErr != nil {
				return errors.Join(stepErr, finishErr)
			}
			return stepErr
		}
		return finishErr
	})
}

// checkIntegrity 核对 SQLite 完整性检查结果，保留读取与关闭错误。
func checkIntegrity(ctx context.Context, path string) (err error) {
	// 1. 打开候选库，并保留连接和查询游标的关闭错误。
	db, err := sql.Open("sqlite", databaseURI(path))
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := db.Close(); closeErr != nil {
			err = errors.Join(err, closeErr)
		}
	}()

	rows, err := db.QueryContext(ctx, "PRAGMA integrity_check")
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil {
			err = errors.Join(err, closeErr)
		}
	}()

	// 2. 读取完整结果；SQLite 仅返回一行 ok 时接受该候选库。
	var results []string
	for rows.Next() {
		var result string
		if err := rows.Scan(&result); err != nil {
			return err
		}
		results = append(results, result)
	}
	if err := rows.Err(); err != nil {
		return err
	}

	if len(results) != 1 || results[0] != integrityOK {
		return fmt.Errorf("candidate integrity_check: %s", strings.Join(results, "\n"))
	}
	return nil
}

// databaseURI 生成指向已有 SQLite 文件的读写 URI，保留 Windows 盘符。
func databaseURI(path string) string {
	p := filepath.ToSlash(path)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p // Windows 盘符需写为 file:///C:/...。
	}
	return (&url.URL{Scheme: "file", Path: p, RawQuery: "mode=rw"}).String()
}

// syncFile 刷新候选数据库文件，并合并同步与关闭时的错误。
func syncFile(path string) (err error) {
	file, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := file.Close(); closeErr != nil {
			err = errors.Join(err, closeErr)
		}
	}()
	return file.Sync()
}
