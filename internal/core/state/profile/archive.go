package profile

import (
	"context"
	"github.com/AlonaBot/AlonaBot/internal/core/state/database"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// PlatformFor 按会话、实例和基础配置的优先级读取平台设置。
func (s *Store) PlatformFor(ctx context.Context, instance, session, base string) (string, error) {
	var row Profile
	err := database.Transaction(ctx, s.db, func(tx *gorm.DB) error {
		var assignments []Assignment
		if err := tx.Where(Assignment{Instance: instance}).Where(clause.IN{Column: columnSession, Values: []any{"", session}}).Find(&assignments).Error; err != nil {
			return err
		}
		id := ResolveAssignment(assignments, instance, session)
		if id == "" {
			id = base
		}
		return tx.Select("platform_settings").Take(&row, Profile{ID: id}).Error
	})
	return row.PlatformSettings, err
}
