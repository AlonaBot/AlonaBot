package component

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/AlonaBot/AlonaBot/internal/core/state/database"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ErrStaleGeneration 表示提交时 ActiveGeneration 已不是调用方预期的旧值。
var ErrStaleGeneration = errors.New("ActiveGeneration changed; stale candidate rejected")

type generation struct {
	GenerationID      string `gorm:"column:generation_id;primaryKey"`
	PluginID          string `gorm:"column:plugin_id"`
	ConfigCorrections string `gorm:"column:config_corrections"`
	ConfigSnapshot    string `gorm:"column:config_snapshot"`
	CreatedAt         int64  `gorm:"column:created_at;autoCreateTime:false"` // 毫秒
	CommittedAt       *int64 `gorm:"column:committed_at"`                    // NULL 表示尚未提交
}

// TableName 返回候选和已提交代次共用的表名。
func (generation) TableName() string { return "generation" }

type pluginState struct {
	PluginID                   string         `gorm:"column:plugin_id;primaryKey"`
	ActiveGeneration           sql.NullString `gorm:"column:active_generation"`
	Enabled                    bool           `gorm:"column:enabled"`
	AdapterInstancesRestricted bool           `gorm:"column:adapter_instances_restricted"` // false 允许全部 Adapter 实例；true 只允许 plugin_adapter_permission 所列实例，空名单拒绝全部。
}

// TableName 返回组件启用标记和活跃代次指针的表名。
func (pluginState) TableName() string { return "plugin_state" }

// AddGeneration 持久化一个候选代次（尚未提交）。配置快照只能含 secret 引用，不含明文。
func (s *Store) AddGeneration(ctx context.Context, pluginID, generationID, configSnapshot string) error {
	return s.db.WithContext(ctx).Create(&generation{
		GenerationID: generationID, PluginID: pluginID, ConfigSnapshot: configSnapshot, ConfigCorrections: "[]",
		CreatedAt: time.Now().UnixMilli(),
	}).Error
}

// CommitActive 在一个事务内把 ActiveGeneration 从 expectedOld 切换为 newGen，并写入 COMMITTED 标记。
// expectedOld 为空表示首次激活。实际旧值不同返回 ErrStaleGeneration；事务内只操作元数据，不等待插件 RPC。
func (s *Store) CommitActive(ctx context.Context, pluginID, expectedOld, newGen string) error {
	return database.Transaction(ctx, s.db, func(tx *gorm.DB) error {
		// 1. 核对当前 Active 等于调用方预期的旧值。
		var current pluginState
		err := tx.Where(clause.Eq{Column: clause.PrimaryColumn, Value: pluginID}).Take(&current).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return fmt.Errorf("plugin %s: %w", pluginID, database.ErrNotFound)
		} else if err != nil {
			return err
		}
		if current.ActiveGeneration.String != expectedOld {
			return fmt.Errorf("%w: expected %q, got %q", ErrStaleGeneration, expectedOld, current.ActiveGeneration.String)
		}

		// 2. 给属于该插件且尚未提交的新代次写入 COMMITTED 标记。
		var candidate generation
		err = tx.Where(clause.Eq{Column: clause.PrimaryColumn, Value: newGen}).Take(&candidate).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if errors.Is(err, gorm.ErrRecordNotFound) || candidate.PluginID != pluginID || candidate.CommittedAt != nil {
			return fmt.Errorf("generation %s does not exist, does not belong to plugin %s, or was already committed", newGen, pluginID)
		}
		var installed installation
		if err := tx.Where(clause.Eq{Column: clause.PrimaryColumn, Value: pluginID}).Take(&installed).Error; err != nil {
			return err
		}
		if err := checkActiveCommitRoutes(tx, installed.Install, newGen); err != nil {
			return err
		}
		committedAt := time.Now().UnixMilli()
		candidate.CommittedAt = &committedAt
		if err := tx.Save(&candidate).Error; err != nil {
			return err
		}

		// 3. 切换 Active；事务内保留其余状态字段。
		current.ActiveGeneration = sql.NullString{String: newGen, Valid: true}
		if err := activateConfig(tx, candidate); err != nil {
			return err
		}
		return tx.Save(&current).Error
	})
}

// Active 返回插件当前的 ActiveGeneration（未激活时为空）。只有已 COMMITTED 的代次能成为 Active。
func (s *Store) Active(ctx context.Context, pluginID string) (string, error) {
	var row pluginState
	err := s.db.WithContext(ctx).Where(clause.Eq{Column: clause.PrimaryColumn, Value: pluginID}).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", fmt.Errorf("plugin %s: %w", pluginID, database.ErrNotFound)
	}
	return row.ActiveGeneration.String, err
}

// SetEnabled 持久化启用状态。
func (s *Store) SetEnabled(ctx context.Context, pluginID string, enabled bool) error {
	return database.Transaction(ctx, s.db, func(tx *gorm.DB) error {
		var row pluginState
		err := tx.Where(clause.Eq{Column: clause.PrimaryColumn, Value: pluginID}).Take(&row).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return fmt.Errorf("plugin %s: %w", pluginID, database.ErrNotFound)
		}
		if err != nil {
			return err
		}
		row.Enabled = enabled
		return tx.Save(&row).Error
	})
}

// Enabled 读取启用状态。
func (s *Store) Enabled(ctx context.Context, pluginID string) (bool, error) {
	var row pluginState
	err := s.db.WithContext(ctx).Where(clause.Eq{Column: clause.PrimaryColumn, Value: pluginID}).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, fmt.Errorf("plugin %s: %w", pluginID, database.ErrNotFound)
	}
	return row.Enabled, err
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
