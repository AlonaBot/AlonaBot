package gormdb

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
	"github.com/libtnb/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// slowQueryThreshold sets how long a query can take before it is logged as slow.
const slowQueryThreshold = 200 * time.Millisecond

// newGormLogger reports slow and failed SQL through the session logger.
// It logs placeholders in place of bound values, which may contain secrets.
func newGormLogger(l *slog.Logger) logger.Interface {
	return logger.NewSlogLogger(slog.New(queryHandler{l.Handler()}), logger.Config{
		SlowThreshold:        slowQueryThreshold,
		LogLevel:             logger.Warn,
		ParameterizedQueries: true,
	})
}

// queryHandler keeps GORM's source location and parameterized trace intact.
type queryHandler struct{ slog.Handler }

// Handle summarizes the database operation without copying SQL or bound values into the message.
func (h queryHandler) Handle(ctx context.Context, r slog.Record) error {
	r.Attrs(func(attr slog.Attr) bool {
		if attr.Key != "trace" || attr.Value.Kind() != slog.KindGroup {
			return true
		}
		var duration, rows, failure string
		for _, field := range attr.Value.Group() {
			switch field.Key {
			case "duration":
				duration = field.Value.String()
			case "rows":
				rows = ", " + field.Value.String() + " rows"
			case "error":
				failure = field.Value.String()
			}
		}
		switch r.Level {
		case slog.LevelWarn:
			r.Message = fmt.Sprintf("Slow SQL query took %s (threshold %s%s)", duration, slowQueryThreshold, rows)
		case slog.LevelError:
			r.Message = fmt.Sprintf("SQL query failed after %s%s: %s", duration, rows, failure)
		}
		return false
	})
	return h.Handler.Handle(ctx, r)
}

// wrap initializes GORM on a managed connection and joins any error returning that connection to the pool.
func wrap(ctx context.Context, db *sql.DB) (*gorm.DB, error) {
	// Acquire the connection with ctx because the driver's version query uses
	// Background and could otherwise wait for the pool after cancellation.
	conn, err := db.Conn(ctx)
	if err != nil {
		return nil, err
	}
	dialector := sqlite.New(sqlite.Config{Conn: conn})
	wrapped, err := gorm.Open(dialector, &gorm.Config{Logger: newGormLogger(registry.ComponentLogger(ctx))})
	closeError := conn.Close()
	if err != nil || closeError != nil {
		return nil, errors.Join(err, closeError)
	}

	// Use the managed pool for all queries after returning the startup connection.
	dialector.(*sqlite.Dialector).Conn = db
	wrapped.ConnPool = db
	wrapped.Statement.ConnPool = db
	return wrapped, nil
}
