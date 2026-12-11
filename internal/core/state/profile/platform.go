package profile

import (
	"context"

	"github.com/AlonaBot/AlonaBot/internal/core/state/database"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// PutPlatform 替换配置文件的平台覆盖，保留身份与会话访问设置。
func (s *Store) PutPlatform(ctx context.Context, id, settings string) error {
	return database.Transaction(ctx, s.db, func(tx *gorm.DB) error {
		var row Profile
		if err := tx.Where(clause.Eq{Column: clause.PrimaryColumn, Value: id}).Take(&row).Error; err != nil {
			return err
		}
		row.PlatformSettings = settings
		return tx.Save(&row).Error
	})
}
