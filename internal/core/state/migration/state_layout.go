package migration

import (
	"database/sql"
	"fmt"
	"log/slog"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const columnConfigRevision = "revision"

// 版本 6 的转换模型固定旧列和新列，独立于后续业务模型。
type layoutActiveConfig struct {
	PluginID                             string `gorm:"primaryKey"`
	GenerationID                         string
	Revision                             uint64
	ConfigJSON, SecretPaths, Corrections string
}

// TableName 指定版本 6 的生效配置表。
func (layoutActiveConfig) TableName() string { return "active_config" }

type legacyConfigRevision struct {
	PluginID                             string `gorm:"primaryKey"`
	Revision                             uint64 `gorm:"primaryKey;autoIncrement:false"`
	ConfigJSON, SecretPaths, Corrections string
}

// TableName 指定版本 4 至 5 的配置修订表。
func (legacyConfigRevision) TableName() string { return "config_revision" }

type layoutProfile struct {
	ID                                                         string `gorm:"primaryKey"`
	Name, Color                                                string
	ProfileSeq                                                 int64
	PlatformSettings, SessionAccessMode, SessionAccessSessions string
}

// TableName 指定版本 6 的配置文件表。
func (layoutProfile) TableName() string { return "profile" }

type legacyPlatform struct {
	ProfileID string `gorm:"primaryKey"`
	Settings  string
}

// TableName 指定版本 5 的平台覆盖表。
func (legacyPlatform) TableName() string { return "profile_platform" }

type legacySessionAccess struct {
	ProfileID      string `gorm:"primaryKey"`
	Mode, Sessions string
}

// TableName 指定版本 5 的会话访问表。
func (legacySessionAccess) TableName() string { return "profile_session_access" }

type layoutPluginState struct {
	PluginID                            string `gorm:"primaryKey"`
	ActiveGeneration                    sql.NullString
	Enabled, AdapterInstancesRestricted bool
}

// TableName 指定版本 6 的插件状态表。
func (layoutPluginState) TableName() string { return "plugin_state" }

type legacyAdapterRestriction struct {
	PluginID string `gorm:"primaryKey"`
}

// TableName 指定版本 5 的实例访问收紧标记表。
func (legacyAdapterRestriction) TableName() string { return "plugin_adapter_restriction" }

// migrateStateLayout 合并单份配置与属性；转换和旧表删除共用调用方的迁移事务。
func migrateStateLayout(tx *gorm.DB) ([]slog.Attr, error) {
	// 1. 先复制当前指针所引用的完整配置，缺失引用保留错误并回滚。
	if err := migrateActiveConfigs(tx); err != nil {
		return nil, err
	}

	// 2. 保留 Profile 的原始 JSON 和实例访问模式，再移除旧表。
	if err := migrateProfileSettings(tx); err != nil {
		return nil, err
	}
	var restrictions []legacyAdapterRestriction
	if err := tx.Find(&restrictions).Error; err != nil {
		return nil, fmt.Errorf("read adapter restrictions: %w", err)
	}
	for _, restriction := range restrictions {
		var current layoutPluginState
		if err := tx.Where(clause.Eq{Column: clause.PrimaryColumn, Value: restriction.PluginID}).Take(&current).Error; err != nil {
			return nil, fmt.Errorf("read restricted plugin %s: %w", restriction.PluginID, err)
		}
		current.AdapterInstancesRestricted = true
		if err := tx.Save(&current).Error; err != nil {
			return nil, fmt.Errorf("migrate adapter restriction for %s: %w", restriction.PluginID, err)
		}
	}
	if err := tx.Exec(stateLayoutFinish).Error; err != nil {
		return nil, fmt.Errorf("remove previous state tables: %w", err)
	}
	return nil, nil
}

// migrateActiveConfigs 将每个生效指针对应的修订内容复制到同一行。
func migrateActiveConfigs(tx *gorm.DB) error {
	var configurations []layoutActiveConfig
	if err := tx.Find(&configurations).Error; err != nil {
		return fmt.Errorf("read active configurations: %w", err)
	}
	for _, current := range configurations {
		var revision legacyConfigRevision
		if err := tx.Where(&legacyConfigRevision{PluginID: current.PluginID}).
			Where(clause.Eq{Column: columnConfigRevision, Value: current.Revision}).Take(&revision).Error; err != nil {
			return fmt.Errorf("read active configuration for %s at revision %d: %w", current.PluginID, current.Revision, err)
		}
		current.ConfigJSON, current.SecretPaths, current.Corrections = revision.ConfigJSON, revision.SecretPaths, revision.Corrections
		if err := tx.Save(&current).Error; err != nil {
			return fmt.Errorf("migrate active configuration for %s: %w", current.PluginID, err)
		}
	}
	return nil
}

// migrateProfileSettings 将平台覆盖和会话访问属性合入所属 Profile，保留缺省值和原始 JSON。
func migrateProfileSettings(tx *gorm.DB) error {
	var platforms []legacyPlatform
	if err := tx.Find(&platforms).Error; err != nil {
		return fmt.Errorf("read profile platforms: %w", err)
	}
	for _, platform := range platforms {
		var current layoutProfile
		if err := tx.Where(clause.Eq{Column: clause.PrimaryColumn, Value: platform.ProfileID}).Take(&current).Error; err != nil {
			return fmt.Errorf("read platform profile %s: %w", platform.ProfileID, err)
		}
		current.PlatformSettings = platform.Settings
		if err := tx.Save(&current).Error; err != nil {
			return fmt.Errorf("migrate platform profile %s: %w", platform.ProfileID, err)
		}
	}
	var access []legacySessionAccess
	if err := tx.Find(&access).Error; err != nil {
		return fmt.Errorf("read profile session access: %w", err)
	}
	for _, entry := range access {
		var current layoutProfile
		if err := tx.Where(clause.Eq{Column: clause.PrimaryColumn, Value: entry.ProfileID}).Take(&current).Error; err != nil {
			return fmt.Errorf("read session access profile %s: %w", entry.ProfileID, err)
		}
		current.SessionAccessMode, current.SessionAccessSessions = entry.Mode, entry.Sessions
		if err := tx.Save(&current).Error; err != nil {
			return fmt.Errorf("migrate session access profile %s: %w", entry.ProfileID, err)
		}
	}
	return nil
}
