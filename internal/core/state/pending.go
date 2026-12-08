package state

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/AlonaBot/AlonaBot/internal/core/state/database"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type pendingConfig struct {
	PendingConfig   `gorm:"embedded"`
	UpdatedAtMillis int64 `gorm:"column:updated_at;autoUpdateTime:false"` // 毫秒，保留显式零值
}

// TableName 返回待生效配置使用的表名。
func (pendingConfig) TableName() string { return "pending_config" }

// PendingConfig 记录尚未激活的配置编辑，BaseGeneration 是它写入时插件所处的 ActiveGeneration。
type PendingConfig struct {
	PluginID       string    `gorm:"column:plugin_id;primaryKey"` // 所属插件，主键
	BaseGeneration string    `gorm:"column:base_generation"`      // 所基于的代次；插件尚无 Active 时为空串
	BaseRevision   uint64    `gorm:"column:base_revision"`
	ConfigJSON     string    `gorm:"column:config_json"` // 已规范化的完整 JSON 对象
	UpdatedAt      time.Time `gorm:"-"`                  // 最后一次写入时间，按毫秒存取
}

// GetPendingConfig 读取插件的 Pending 配置；没有记录时返回 database.ErrNotFound。
func (s *Store) GetPendingConfig(ctx context.Context, pluginID string) (PendingConfig, error) {
	p := PendingConfig{PluginID: pluginID}
	var row pendingConfig
	err := s.db.WithContext(ctx).Where(clause.Eq{Column: clause.PrimaryColumn, Value: pluginID}).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return p, fmt.Errorf("plugin %s: pending config: %w", pluginID, database.ErrNotFound)
	}
	if err != nil {
		return p, err
	}
	row.UpdatedAt = time.UnixMilli(row.UpdatedAtMillis)
	return row.PendingConfig, nil
}

// PutPendingConfig 覆盖写入插件的 Pending 配置。
func (s *Store) PutPendingConfig(ctx context.Context, p PendingConfig) error {
	return s.db.WithContext(ctx).Clauses(clause.OnConflict{UpdateAll: true}).Create(&pendingConfig{PendingConfig: p, UpdatedAtMillis: p.UpdatedAt.UnixMilli()}).Error
}

// DeletePendingConfig 删除插件的 Pending 配置；没有记录时不报错。
func (s *Store) DeletePendingConfig(ctx context.Context, pluginID string) error {
	return s.db.WithContext(ctx).Where(clause.Eq{Column: clause.PrimaryColumn, Value: pluginID}).Delete(&pendingConfig{}).Error
}

// GenerationConfig 读取某个代次保存的配置快照；代次不存在时返回 database.ErrNotFound。
func (s *Store) GenerationConfig(ctx context.Context, generationID string) (string, error) {
	var row generation
	err := s.db.WithContext(ctx).Where(clause.Eq{Column: clause.PrimaryColumn, Value: generationID}).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", fmt.Errorf("generation %s: %w", generationID, database.ErrNotFound)
	}
	return row.ConfigSnapshot, err
}
