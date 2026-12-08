package state

import (
	"context"

	"github.com/AlonaBot/AlonaBot/internal/core/state/chat"
	"github.com/AlonaBot/AlonaBot/internal/core/state/database"
	"github.com/AlonaBot/AlonaBot/internal/core/state/profile"
	"gorm.io/gorm"
)

// DeleteChat 原子删除聊天目录条目与该实例的单独会话绑定；session 为已校验的完整 sid。
func (s *Store) DeleteChat(ctx context.Context, key chat.Key, session string) error {
	return database.Transaction(ctx, s.db, func(tx *gorm.DB) error {
		if err := profile.DeleteSessionAssignment(tx, key.InstanceID, session); err != nil {
			return err
		}
		return chat.Delete(tx, key)
	})
}
