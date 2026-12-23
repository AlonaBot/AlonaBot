package gormdb

import (
	"context"
	"fmt"
	"time"

	"github.com/AlonaBot/AlonaBot/sdk/internal/dbhook"
	"gorm.io/gorm"
)

// ledgerRow records one completed migration.
type ledgerRow struct {
	ID        uint32 `gorm:"primaryKey;autoIncrement:false"` // Completed migration ID.
	AppliedAt int64  `gorm:"not null"`                       // Completion time in Unix milliseconds.
}

// TableName returns the fixed migration ledger table name.
func (ledgerRow) TableName() string { return dbhook.LedgerTable }

// runVersioned applies pending steps in order.
// Each Up function and ledger entry share a transaction. A failed step rolls back and stops later steps.
// Up must query through its transaction to avoid waiting on the same dedicated connection.
func runVersioned(ctx context.Context, db *gorm.DB, migrations []Migration) error {
	// 1. Validate the list and load completed IDs from the migration ledger.
	if err := checkMigrations(migrations); err != nil {
		return err
	}
	q := db.WithContext(ctx)
	if err := q.Exec(dbhook.LedgerDDL).Error; err != nil {
		return fmt.Errorf("create migration ledger: %w", err)
	}
	var applied []uint32
	if err := q.Model(&ledgerRow{}).Pluck("id", &applied).Error; err != nil {
		return err
	}
	done := make(map[uint32]bool, len(applied))
	for _, id := range applied {
		done[id] = true
	}

	// 2. Commit each pending step and its ledger entry together, stopping on the first error.
	for _, m := range migrations {
		if done[m.ID] {
			continue
		}
		err := q.Transaction(func(tx *gorm.DB) error {
			if err := m.Up(ctx, tx); err != nil {
				return err
			}
			return tx.Create(&ledgerRow{ID: m.ID, AppliedAt: time.Now().UnixMilli()}).Error
		})
		if err != nil {
			return fmt.Errorf("migration %d failed: %w", m.ID, err)
		}
	}
	return nil
}
