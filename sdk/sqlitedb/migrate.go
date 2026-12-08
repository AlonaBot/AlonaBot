package sqlitedb

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"time"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/sdk"
	"github.com/AlonaBot/AlonaBot/sdk/internal/dbhook"
)

// Migration defines a versioned step. IDs must be nonzero and strictly increasing. Keep each ID tied to the same step after release.
type Migration struct {
	ID uint32
	// Up must query through tx, which holds the database's only connection.
	Up func(context.Context, *sql.Tx) error
}

// checkMigrations rejects zero or non-increasing IDs and steps without an Up callback.
func checkMigrations(migrations []Migration) error {
	var last uint32
	for _, migration := range migrations {
		if migration.ID == 0 || migration.ID <= last || migration.Up == nil {
			return &validate.Error{Code: pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, Message: fmt.Sprintf("migration %d must have a nonzero, strictly increasing ID and an Up function (previous ID %d)", migration.ID, last)}
		}
		last = migration.ID
	}
	return nil
}

// appliedMigrations lists completed IDs in ascending order. A missing ledger returns no IDs.
func appliedMigrations(ctx context.Context, db *sql.DB) ([]uint32, error) {
	var exists bool
	if err := db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE type = 'table' AND name = ?)", dbhook.LedgerTable).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		return nil, nil
	}
	rows, err := db.QueryContext(ctx, "SELECT id FROM "+dbhook.LedgerTable+" ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []uint32
	for rows.Next() {
		var id uint32
		if err := rows.Scan(&id); err != nil {
			return ids, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// runVersioned executes pending steps in order and returns the IDs completed in this run.
// Each Up function and ledger entry share a transaction. A failed step rolls back and stops later steps.
// Up must use the supplied transaction to avoid waiting on the same dedicated connection.
func runVersioned(ctx context.Context, db *sql.DB, migrations []Migration) ([]uint32, error) {
	// 1. Validate declarations and load completed IDs from the migration ledger.
	if err := checkMigrations(migrations); err != nil {
		return nil, err
	}
	if _, err := db.ExecContext(ctx, dbhook.LedgerDDL); err != nil {
		return nil, fmt.Errorf("create migration ledger: %w", err)
	}
	applied, err := appliedMigrations(ctx, db)
	if err != nil {
		return nil, err
	}
	done := make(map[uint32]bool, len(applied))
	for _, id := range applied {
		done[id] = true
	}

	// 2. Commit each pending step separately, keeping earlier commits if a step fails.
	var ran []uint32
	for _, migration := range migrations {
		if done[migration.ID] {
			continue
		}
		if err := runMigration(ctx, db, migration); err != nil {
			return ran, fmt.Errorf("migration %d failed: %w", migration.ID, err)
		}
		ran = append(ran, migration.ID)
	}
	return ran, nil
}

// runMigration runs Up and writes the ledger entry in the same transaction. It preserves errors from execution, commit and rollback.
func runMigration(ctx context.Context, db *sql.DB, migration Migration) (err error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() {
		// Roll back even during a panic. ErrTxDone means commit or cancellation already ended the transaction.
		if rollbackError := tx.Rollback(); rollbackError != nil && !errors.Is(rollbackError, sql.ErrTxDone) {
			err = errors.Join(err, rollbackError)
		}
	}()
	if err := migration.Up(ctx, tx); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO "+dbhook.LedgerTable+" (id, applied_at) VALUES (?, ?)", migration.ID, time.Now().UnixMilli()); err != nil {
		return err
	}
	return tx.Commit()
}

// Migrate registers a callback that manages its own schema versions and repeat runs.
//
// Use an idempotent schema step when the plugin manages its own migrations.
//
//	sqlitedb.Migrate(p, func(ctx context.Context, db *sql.DB) error {
//		_, err := db.ExecContext(ctx, "CREATE TABLE IF NOT EXISTS notes (body TEXT NOT NULL)")
//		return err
//	})
//
// Register one migration entry point before the plugin starts. The build
// records this registration as self-managed. A nil fn fails
// registration validation. A callback error fails database preparation.
func Migrate(p *sdk.Plugin, fn func(context.Context, *sql.DB) error) {
	dbhook.Register(p, dbhook.Migrator{Mode: pb.MigrationMode_MIGRATION_MODE_SELF, Check: func() error {
		if fn == nil {
			return fmt.Errorf("migration function is nil")
		}
		return nil
	}, Run: func(ctx context.Context) (*pb.MigrationState, error) {
		db, err := Open(ctx)
		if err != nil {
			return nil, err
		}
		if err := fn(ctx, db); err != nil {
			return nil, err
		}
		return &pb.MigrationState{Mode: pb.MigrationMode_MIGRATION_MODE_SELF, SelfMigrateCompleted: true}, nil
	}})
}

// Migrations registers steps that the SDK runs once per database, in ID order.
//
// Let the SDK run the first schema change once and record it in the ledger.
//
//	sqlitedb.Migrations(p, []sqlitedb.Migration{{ID: 1, Up: func(ctx context.Context, tx *sql.Tx) error {
//		_, err := tx.ExecContext(ctx, "CREATE TABLE bookmarks (url TEXT NOT NULL)")
//		return err
//	}}})
//
// Register before the plugin starts. The build records this registration as
// versioned. Invalid IDs or nil Up callbacks fail registration validation. Each
// step and its ledger entry share a transaction. A failure rolls back that
// step and stops the remaining steps.
func Migrations(p *sdk.Plugin, list []Migration) {
	list = slices.Clone(list)
	dbhook.Register(p, dbhook.Migrator{Mode: pb.MigrationMode_MIGRATION_MODE_VERSIONED, Check: func() error { return checkMigrations(list) }, Run: func(ctx context.Context) (*pb.MigrationState, error) {
		db, err := Open(ctx)
		if err != nil {
			return nil, err
		}
		if _, err := runVersioned(ctx, db, list); err != nil {
			return nil, err
		}
		ids, err := appliedMigrations(ctx, db)
		return &pb.MigrationState{Mode: pb.MigrationMode_MIGRATION_MODE_VERSIONED, CompletedMigrationIds: ids}, err
	}})
}
