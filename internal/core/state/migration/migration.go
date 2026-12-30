// Package migration 升级 Core 状态库，按发布时的表结构转换旧数据。
//
// # 包的组成
//
// [Apply] 在同一事务内应用待执行的迁移并更新状态库版本。
package migration

import (
	"context"
	_ "embed"
	"fmt"
	"log/slog"

	"github.com/AlonaBot/AlonaBot/internal/core/state/database"
	"gorm.io/gorm"
)

// ConfigRevisionSchemaVersion 指定首次持久化独立配置修订的状态库版本。
const ConfigRevisionSchemaVersion = 4

// StateLayoutSchemaVersion 指定生效配置与 Profile 属性合表后的状态库版本。
const StateLayoutSchemaVersion = 6

// schemaVersion 保存当前已完成的状态库版本。
type schemaVersion struct {
	Version int `gorm:"column:version"`
}

// TableName 返回数据库 schema 版本表名。
func (schemaVersion) TableName() string { return "schema_version" }

//go:embed migrations/0001_initial.sql
var initialSchema string

//go:embed migrations/0002_command_menu.sql
var commandMenuSchema string

//go:embed migrations/0003_profile_session_access.sql
var profileSessionAccessSchema string

//go:embed migrations/0004_config_revision.sql
var configRevisionSchema string

//go:embed migrations/0005_v0.6.0.sql
var v060Schema string

//go:embed migrations/0005_v0.6.0_finish.sql
var v060Finish string

//go:embed migrations/0006_state_layout.sql
var stateLayoutSchema string

//go:embed migrations/0006_state_layout_finish.sql
var stateLayoutFinish string

//go:embed migrations/0007_model_usage.sql
var modelUsageSchema string

//go:embed migrations/0008_plugin_presets.sql
var pluginPresetsSchema string

//go:embed migrations/0008_plugin_presets_finish.sql
var pluginPresetsFinish string

//go:embed migrations/0009_tool_descriptions.sql
var toolDescriptionsSchema string

// migration 将一个版本的 SQL 与可选的 Go 数据转换放在同一迁移项中。
type migration struct {
	schema  string
	convert func(*gorm.DB) ([]slog.Attr, error)
}

// migrations 按版本顺序排列，已发布的项保持不变。每个发行版本最多追加一项，
// 发布前的后续改动并入该项，见 docs/standards/compatibility.md。
var migrations = []migration{
	{schema: initialSchema},
	{schema: commandMenuSchema},
	{schema: profileSessionAccessSchema},
	{schema: configRevisionSchema},
	{schema: v060Schema, convert: migrateSessionAddresses},
	{schema: stateLayoutSchema, convert: migrateStateLayout},
	{schema: modelUsageSchema},
	{schema: pluginPresetsSchema, convert: migratePluginPresets},
	{schema: toolDescriptionsSchema},
}

// Apply 在同一事务内执行待应用的迁移，新库从版本 0 开始。
// 已有库须通过只读预检；转换警告仅在提交后记录。
func Apply(ctx context.Context, db *gorm.DB, fresh bool) error {
	// 1. 确定已有版本，只应用缺失的迁移。
	current := 0
	if !fresh {
		var version schemaVersion
		if err := db.WithContext(ctx).Take(&version).Error; err != nil {
			return fmt.Errorf("read schema version: %w", err)
		}
		current = version.Version
	}
	if current > len(migrations) {
		return fmt.Errorf("state database schema version %d is newer than supported version %d", current, len(migrations))
	}
	if current == len(migrations) {
		return nil
	}

	// 2. 将结构变更、数据转换和版本号更新放在同一事务内。
	var warnings []slog.Attr
	err := database.Transaction(ctx, db, func(tx *gorm.DB) error {
		for v := current; v < len(migrations); v++ {
			step := migrations[v]
			if err := tx.Exec(step.schema).Error; err != nil {
				return fmt.Errorf("migrate state database to version %d: %w", v+1, err)
			}
			if step.convert != nil {
				converted, err := step.convert(tx)
				if err != nil {
					return fmt.Errorf("migrate state database to version %d: %w", v+1, err)
				}
				warnings = append(warnings, converted...)
			}
		}
		return tx.Session(&gorm.Session{AllowGlobalUpdate: true}).Model(&schemaVersion{}).Update("version", len(migrations)).Error
	})
	if err != nil {
		return err
	}

	// 3. 仅向管理员公布已经提交的转换记录。
	for _, warning := range warnings {
		slog.Warn("Migrated a conversation with unknown chat type. Review the converted entry and remove unnecessary records.", warning)
	}
	return nil
}
