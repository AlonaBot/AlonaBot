package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"

	"gorm.io/gorm"
)

// Transaction 在一个事务中执行 fn：fn 返回错误时回滚，否则提交。
func Transaction(ctx context.Context, db *gorm.DB, fn func(*gorm.DB) error, opts ...*sql.TxOptions) error {
	var operationErr error
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		operationErr = fn(tx)
		return operationErr
	}, opts...)
	// ctx 取消后 database/sql 异步回滚事务，并发语句只得到 sql.ErrTxDone；补上取消原因，调用方才能按取消处理。
	if errors.Is(err, sql.ErrTxDone) && ctx.Err() != nil {
		err = fmt.Errorf("%w: %w", ctx.Err(), err)
	}
	// SQL 执行错误已由 Trace 记录；这里记录事务开始或提交本身的失败。
	if err != nil && operationErr == nil {
		slog.Log(context.Background(), databaseErrorLevel(ctx, err), fmt.Sprintf("State database transaction failed: %v", err), "error", err)
	}
	return err
}
