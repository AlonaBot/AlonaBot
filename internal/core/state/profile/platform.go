package profile

import (
	"context"

	"gorm.io/gorm/clause"
)

// Platform 保存配置文件的平台设置，JSON 中的 null 表示继承。
type Platform struct {
	ProfileID string `gorm:"column:profile_id;primaryKey"`
	Settings  string `gorm:"column:settings"`
}

// TableName 指定平台设置表。
func (Platform) TableName() string { return "profile_platform" }

// PutPlatform 替换配置文件的平台设置。
func (s *Store) PutPlatform(ctx context.Context, row Platform) error {
	return s.db.WithContext(ctx).Clauses(clause.OnConflict{UpdateAll: true}).Create(&row).Error
}
