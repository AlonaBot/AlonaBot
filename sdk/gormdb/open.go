package gormdb

import (
	"context"

	"github.com/AlonaBot/AlonaBot/sdk/internal/dbhook"
	"github.com/AlonaBot/AlonaBot/sdk/sqlitedb"
	"gorm.io/gorm"
)

// ErrNoDatabase is the same error as [sqlitedb.ErrNoDatabase].
var ErrNoDatabase = sqlitedb.ErrNoDatabase

// Open wraps the managed SQLite connection in GORM.
//
//	db, err := gormdb.Open(ctx)
//
// The SDK reuses the wrapper in the same session and closes the underlying
// connection. See [sqlitedb.Open] for context and availability. Within a
// transaction use its tx, since it holds the only connection.
func Open(ctx context.Context) (*gorm.DB, error) {
	db, err := sqlitedb.Open(ctx)
	if err != nil {
		return nil, err
	}
	wrapped, err := dbhook.GORM(ctx, db, func() (any, error) { return wrap(ctx, db) })
	if err != nil {
		return nil, err
	}
	return wrapped.(*gorm.DB), nil
}
