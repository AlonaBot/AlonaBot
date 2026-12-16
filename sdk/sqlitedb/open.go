// Package sqlitedb exposes managed SQLite through database/sql.
//
// [Open] returns the current session's connection. The SDK closes it at shutdown
// or if preparation fails. [OpenFile] opens an independent database owned by the caller.
// Both use a single connection with WAL, FULL synchronization, foreign keys and a five-second busy timeout.
// [Migrate] registers a self-managed migration. [Migrations] registers versioned steps.
// See [Plugin databases] for a walkthrough.
//
// [Plugin databases]: https://alonabot.github.io/en/docs/tutorial/storage#database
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
	_ "modernc.org/sqlite" // Registers the database/sql driver without linking GORM.
)

// ErrNoDatabase reports that the component has no managed database.
var ErrNoDatabase = errors.New("this plugin has no database")

// Expected settings checked after opening the connection.
const (
	journalModeWAL    = "wal"
	synchronousFull   = 2
	foreignKeysOn     = 1
	busyTimeoutMillis = 5000
)

// sqlitePragmas sets each physical connection's options through the DSN, including replacement connections.
var sqlitePragmas = "_pragma=journal_mode(WAL)&_pragma=synchronous(FULL)&_pragma=foreign_keys(1)&_pragma=busy_timeout(" + strconv.Itoa(busyTimeoutMillis) + ")"

// sqliteTimeParameters preserves the SQLite time format expected by GORM and SQLite time functions.
const sqliteTimeParameters = "_texttotime=1&_inttotime=1&_time_format=sqlite"

// Open returns the managed database connection for the session associated with ctx.
//
//	db, err := sqlitedb.Open(ctx)
//
// Use a handler or lifecycle context, or its descendant. Standalone components
// can use their default session. The SDK reuses this connection and owns Close.
// The database is available from migration until shutdown. Outside that
// period, Open returns a failed-precondition error. A component with no
// managed database returns [ErrNoDatabase]. Only first install can create
// a missing managed file.
//
// Opening reads back and checks the connection settings, and a failed check
// returns an error. gormdb.Open wraps this connection.
//
// Use the supplied tx inside a transaction. A separate query would wait
// for the connection the transaction already holds.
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

// OpenFile opens or creates an independent SQLite database at path.
//
//	db, err := sqlitedb.OpenFile(ctx, filepath.Join(dir, "notes.sqlite"))
//	if err != nil {
//		return err
//	}
//	defer db.Close()
//
// path must be nonempty and contain neither '?' nor '#'. The caller closes
// the returned connection. An open or settings check failure returns an error.
// Inside a transaction, use its tx because it holds the only connection.
func OpenFile(ctx context.Context, path string) (*sql.DB, error) {
	return openFile(ctx, path, true)
}

// openFile opens a SQLite file, optionally creating it, and closes it if validating the settings fails.
func openFile(ctx context.Context, path string, create bool) (*sql.DB, error) {
	// 1. Build the file URI. Set mode=rw when a missing database must fail instead of being recreated.
	if path == "" || strings.ContainsAny(path, "?#") {
		return nil, fmt.Errorf("SQLite path %q is empty or contains ? or #", path)
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	p := filepath.ToSlash(absolute)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p // Windows drive letters need the file:///C:/... form.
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

	// 2. Limit the pool to one connection and verify the settings on that connection.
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

// checkPragmas verifies that the effective connection settings match the managed database requirements.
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
