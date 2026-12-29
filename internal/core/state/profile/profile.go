package profile

import (
	"context"

	"github.com/AlonaBot/AlonaBot/internal/core/state/database"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const columnSequence = "profile_seq"

// Profile 保存配置文件的身份、平台覆盖与会话访问设置。
type Profile struct {
	ID                    string `gorm:"column:id;primaryKey"`
	Name                  string `gorm:"column:name"`
	Color                 string `gorm:"column:color"`
	Sequence              int64  `gorm:"column:profile_seq"`
	PlatformSettings      string `gorm:"column:platform_settings;default:{}"`       // 平台设置的覆盖 JSON；{} 或字段为 null 表示继承；default 的平台值取自 core_config.json。
	SessionAccessMode     string `gorm:"column:session_access_mode;default:all"`    // all、allow 或 deny。
	SessionAccessSessions string `gorm:"column:session_access_sessions;default:[]"` // [Session] 的 JSON 数组；allow 模式下空数组拒绝全部会话。
}

// TableName 指定配置文件表。
func (Profile) TableName() string { return "profile" }

// Snapshot 提供同一状态库快照中的配置文件、组件方案与全部管理设置。
type Snapshot struct {
	Profiles        []Profile
	Assignments     []Assignment
	Presets         []Preset
	PresetOverrides []PresetOverride
	Plugins         []Plugin
	Tools           []Tool
}

// Snapshot 在一个事务中读取配置文件管理快照。
func (s *Store) Snapshot(ctx context.Context) (Snapshot, error) {
	var result Snapshot
	err := database.Transaction(ctx, s.db, func(tx *gorm.DB) error {
		for _, rows := range []any{&result.Profiles, &result.Assignments, &result.Presets, &result.PresetOverrides, &result.Plugins, &result.Tools} {
			if err := tx.Find(rows).Error; err != nil {
				return err
			}
		}
		return nil
	})
	return result, err
}

// Create 分配创建顺序并复制来源的装配设置（沿用相同组件方案引用），会话指定留在来源。
func (s *Store) Create(ctx context.Context, row Profile, copyFrom string, validate OverrideValidator) error {
	return database.Transaction(ctx, s.db, func(tx *gorm.DB) error {
		// 1. 为新配置文件分配顺序和身份。
		var last Profile
		if err := tx.Order(clause.OrderByColumn{Column: clause.Column{Name: columnSequence}, Desc: true}).Take(&last).Error; err != nil {
			return err
		}
		row.Sequence = last.Sequence + 1
		if err := tx.Create(&row).Error; err != nil {
			return err
		}
		if copyFrom == "" {
			return nil
		}

		// 2. 复制来源的插件开关、配置方案绑定、平台设置、工具策略与会话访问列表。
		var source Profile
		if err := tx.Where(clause.Eq{Column: clause.PrimaryColumn, Value: copyFrom}).Take(&source).Error; err != nil {
			return err
		}
		var plugins []Plugin
		var tools []Tool
		for _, query := range []struct{ key, rows any }{
			{&Plugin{ProfileID: copyFrom}, &plugins},
			{&Tool{ProfileID: copyFrom}, &tools},
		} {
			if err := tx.Where(query.key).Find(query.rows).Error; err != nil {
				return err
			}
		}
		for _, plugin := range plugins {
			plugin.ProfileID = row.ID
			if err := tx.Create(&plugin).Error; err != nil {
				return err
			}
		}
		for _, tool := range tools {
			tool.ProfileID = row.ID
			if err := tx.Create(&tool).Error; err != nil {
				return err
			}
		}
		row.PlatformSettings = source.PlatformSettings
		row.SessionAccessMode = source.SessionAccessMode
		row.SessionAccessSessions = source.SessionAccessSessions
		if err := tx.Save(&row).Error; err != nil {
			return err
		}

		return ValidateOverrides(tx, "", validate)
	})
}

// Update 在事务中修改名称与颜色，保留创建顺序。
func (s *Store) Update(ctx context.Context, id string, name, color *string) error {
	return database.Transaction(ctx, s.db, func(tx *gorm.DB) error {
		var row Profile
		if err := tx.Where(clause.Eq{Column: clause.PrimaryColumn, Value: id}).Take(&row).Error; err != nil {
			return err
		}
		if name != nil {
			row.Name = *name
		}
		if color != nil {
			row.Color = *color
		}
		return tx.Save(&row).Error
	})
}

// Delete 删除配置文件并由外键级联清除设置与指定。
func (s *Store) Delete(ctx context.Context, id string) error {
	return s.db.WithContext(ctx).Where(clause.Eq{Column: clause.PrimaryColumn, Value: id}).Delete(&Profile{}).Error
}
