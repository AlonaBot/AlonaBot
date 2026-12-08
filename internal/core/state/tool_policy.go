package state

import (
	"context"
	"errors"
	"fmt"

	"github.com/AlonaBot/AlonaBot/internal/core/state/database"
	"github.com/AlonaBot/AlonaBot/internal/core/state/policy"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// SetToolPolicy 在同一事务内核对全部安装记录并保存覆盖；UNSPECIFIED 删除覆盖。
// 调用方负责策略取值校验；安装记录缺失时返回 database.ErrNotFound。
func (s *Store) SetToolPolicy(ctx context.Context, rows ...policy.Tool) error {
	return database.Transaction(ctx, s.db, func(tx *gorm.DB) error {
		for index, row := range rows {
			// 删除也要求存在安装记录；后续任一项失败时回滚先前写入。
			var installed installation
			err := tx.Where(clause.Eq{Column: clause.PrimaryColumn, Value: row.PluginID}).Take(&installed).Error
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return fmt.Errorf("items[%d] plugin %s: %w", index, row.PluginID, database.ErrNotFound)
			}
			if err != nil {
				return fmt.Errorf("items[%d]: %w", index, err)
			}
			err = policy.SetTool(tx, row)
			if err != nil {
				return fmt.Errorf("items[%d]: %w", index, err)
			}
		}
		return nil
	})
}
