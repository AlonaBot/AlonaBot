package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/AlonaBot/AlonaBot/internal/core/logging"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// LogOpenFailure 记录状态库打开、迁移或权限核对失败，保留请求取消的日志级别。
func LogOpenFailure(ctx context.Context, err error) {
	slog.Log(ctx, databaseErrorLevel(ctx, err), fmt.Sprintf("Failed to open or verify the state database: %v", err), "error", err)
}

// stateLogger 将数据库执行故障交给 Core 日志，避免输出可能包含秘密的 SQL。
type stateLogger struct{ logger.Interface }

// Trace 记录数据库执行故障，保留取消类别并省略可能包含秘密的 SQL。
func (stateLogger) Trace(ctx context.Context, _ time.Time, _ func() (string, int64), err error) {
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		slog.Log(ctx, databaseErrorLevel(ctx, err), fmt.Sprintf("State database operation failed: %v", err), "error", err)
	}
}

// databaseErrorLevel 将请求结束相关的数据库错误归为调试级别，独立存储错误保留严重级别。
func databaseErrorLevel(ctx context.Context, err error) slog.Level {
	// 请求生命周期结束无需严重告警，按返回的错误分类以保留独立存储故障的级别；
	// sql.ErrTxDone 只在 ctx 已结束时归为取消，其他情况说明事务被误用。
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, sql.ErrTxDone) && ctx.Err() != nil {
		return slog.LevelDebug
	}
	return logging.LevelCritical
}
