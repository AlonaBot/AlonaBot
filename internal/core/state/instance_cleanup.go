package state

import (
	"context"

	"github.com/AlonaBot/AlonaBot/internal/core/state/chat"
	"github.com/AlonaBot/AlonaBot/internal/core/state/database"
	"github.com/AlonaBot/AlonaBot/internal/core/state/profile"
	"gorm.io/gorm"
)

// DeleteInstanceState 原子清除已删除实例的游标、Profile 指定和会话访问名单引用。
// 名单的访问模式保持原值，空 allow 名单仍拒绝全部会话。
func (s *Store) DeleteInstanceState(ctx context.Context, instances []string) error {
	return database.Transaction(ctx, s.db, func(tx *gorm.DB) error {
		for _, instance := range instances {
			if err := chat.DeleteCursor(tx, instance); err != nil {
				return err
			}
			if err := profile.DeleteInstanceAssignments(tx, instance); err != nil {
				return err
			}
		}
		return profile.PruneInstanceAccess(tx, instances)
	})
}
