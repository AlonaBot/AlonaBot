package gormdb

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"time"

	"github.com/AlonaBot/AlonaBot/sdk/internal/dbhook"
	"github.com/libtnb/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// slowQueryThreshold 超过它的 SQL 会以慢查询记录。
const slowQueryThreshold = 200 * time.Millisecond

// newGormLogger 经所属 Session 的 Logger 记录慢查询与错误 SQL。
// ParameterizedQueries 使日志只含占位符 SQL，绑定参数（可能是业务数据或 secret）不进入日志。
func newGormLogger(l *slog.Logger) logger.Interface {
	return logger.NewSlogLogger(l, logger.Config{
		SlowThreshold:        slowQueryThreshold,
		LogLevel:             logger.Warn,
		ParameterizedQueries: true,
	})
}

// wrap 为受管 SQLite 连接池初始化 GORM，初始化失败时保留错误及专用连接归还错误。
func wrap(ctx context.Context, db *sql.DB) (*gorm.DB, error) {
	// libtnb 初始化时以 Background 查询 SQLite 版本；先按调用方 ctx 取得物理连接，
	// 避免单连接池被事务占用时，初始化查询忽略迁移取消并一直等待。
	conn, err := db.Conn(ctx)
	if err != nil {
		return nil, err
	}
	dialector := sqlite.New(sqlite.Config{Conn: conn})
	wrapped, err := gorm.Open(dialector, &gorm.Config{Logger: newGormLogger(dbhook.Logger(ctx))})
	closeError := conn.Close()
	if err != nil || closeError != nil {
		return nil, errors.Join(err, closeError)
	}
	// 初始化专用的 *sql.Conn 已归还，之后全部操作使用原来的受管连接池。
	dialector.(*sqlite.Dialector).Conn = db
	wrapped.ConnPool = db
	wrapped.Statement.ConnPool = db
	return wrapped, nil
}
