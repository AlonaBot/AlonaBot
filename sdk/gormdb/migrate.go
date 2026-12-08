// Package gormdb exposes a plugin's managed SQLite database through GORM.
//
// [Open] wraps the current session's managed connection in a *gorm.DB.
// Register self-managed migrations with [Migrate] or versioned steps with [Migrations].
// See [Plugin databases] for a walkthrough.
//
// [Plugin databases]: https://alonabot.github.io/en/docs/tutorial/storage#database
package gormdb

import (
	"context"
	"fmt"
	"slices"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/sdk"
	"github.com/AlonaBot/AlonaBot/sdk/internal/dbhook"
	"gorm.io/gorm"
)

// Migration defines a versioned step. IDs must be nonzero and strictly increasing. Keep each ID tied to the same step after release.
type Migration struct {
	ID uint32
	// Up must use tx for queries. The transaction holds the database's only connection.
	Up func(context.Context, *gorm.DB) error
}

// checkMigrations rejects zero or non-increasing IDs and steps without an Up callback.
func checkMigrations(migrations []Migration) error {
	var last uint32
	for _, m := range migrations {
		if m.ID == 0 || m.ID <= last || m.Up == nil {
			return &validate.Error{Code: pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, Message: fmt.Sprintf("migration %d must have a nonzero, strictly increasing ID and an Up function (previous ID %d)", m.ID, last)}
		}
		last = m.ID
	}
	return nil
}

// Migrate registers a callback that manages its own schema versions and repeat runs.
//
// Let GORM reconcile your model with the database on each migration run.
//
//	gormdb.Migrate(p, func(ctx context.Context, db *gorm.DB) error {
//		return db.WithContext(ctx).AutoMigrate(&Note{})
//	})
//
// Register one migration entry point before the plugin starts. The build
// records this registration as self-managed. A nil fn fails
// registration validation. A callback error fails database preparation.
func Migrate(p *sdk.Plugin, fn func(context.Context, *gorm.DB) error) {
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
// Create the initial table in a versioned migration tracked by the SDK.
//
//	gormdb.Migrations(p, []gormdb.Migration{{ID: 1, Up: func(ctx context.Context, tx *gorm.DB) error {
//		return tx.WithContext(ctx).Migrator().CreateTable(&Note{})
//	}}})
//
// Register before the plugin starts. The build records this registration as
// versioned. Invalid IDs or nil Up callbacks fail registration validation. Each
// step commits with its ledger entry. A failure rolls back that step and stops
// the remaining steps.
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
