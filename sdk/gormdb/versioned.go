package gormdb

import (
	"context"
	"fmt"
	"time"

	"github.com/AlonaBot/AlonaBot/sdk/internal/dbhook"
	"gorm.io/gorm"
)

// ledgerRow 对应迁移账本中的一行。
type ledgerRow struct {
	ID        uint32 `gorm:"primaryKey;autoIncrement:false"` // 已完成的迁移 ID
	AppliedAt int64  `gorm:"not null"`                       // 完成时刻，UTC 毫秒
}

// TableName 返回固定的账本表名。
func (ledgerRow) TableName() string { return dbhook.LedgerTable }

// appliedMigrations lists completed IDs in ascending order. A missing ledger returns no IDs.
func appliedMigrations(ctx context.Context, db *gorm.DB) ([]uint32, error) {
	q := db.WithContext(ctx)
	var exists bool
	if err := q.Raw("SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE type = 'table' AND name = ?)", dbhook.LedgerTable).Scan(&exists).Error; err != nil {
		return nil, err
	}
	if !exists {
		return nil, nil
	}
	var ids []uint32
	err := q.Model(&ledgerRow{}).Order("id").Pluck("id", &ids).Error
	return ids, err
}

// runVersioned applies pending steps in order and returns the newly completed IDs.
// Each Up function and ledger entry share a transaction. A failed step rolls back and stops later steps.
// Up must query through its transaction to avoid waiting on the same dedicated connection.
func runVersioned(ctx context.Context, db *gorm.DB, migrations []Migration) ([]uint32, error) {
	// 1. 校验迁移列表，确保账本存在并读出已完成的 ID。
	if err := checkMigrations(migrations); err != nil {
		return nil, err
	}
	q := db.WithContext(ctx)
	if err := q.Exec(dbhook.LedgerDDL).Error; err != nil {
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

	// 2. 逐个执行未完成的迁移，每步与账本记录同事务提交；失败即停止。
	var ran []uint32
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
			return ran, fmt.Errorf("migration %d failed: %w", m.ID, err)
		}
		ran = append(ran, m.ID)
	}
	return ran, nil
}
