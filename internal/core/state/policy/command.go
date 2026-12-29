package policy

import (
	"context"
	"database/sql"

	"github.com/AlonaBot/AlonaBot/internal/core/state/database"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	columnScope     = "scope"
	columnAdapterID = "adapter_id"
	columnDenyKind  = "kind"
	columnSubjectID = "subject_id"
	columnNames     = "names"
)

// Command 保存插件一个作用域的显式覆盖；Scope 的编码由策略服务定义。
type Command struct {
	PluginID    string     `gorm:"column:plugin_id;primaryKey"`
	Scope       string     `gorm:"column:scope;primaryKey"`
	Permissions []string   `gorm:"column:permissions;serializer:json"` // nil 为 NULL，空切片为 []
	Enabled     *bool      `gorm:"column:enabled"`                     // nil 表示没有覆盖
	Names       [][]string `gorm:"column:names;serializer:json"`       // nil 为 NULL；第一项为主名，仅路由作用域使用
}

// TableName 指定命令策略表。
func (Command) TableName() string { return "command_policy" }

// GlobalDeny 保存 Adapter 作用域中的用户或会话禁止；Kind 由策略服务校验。
type GlobalDeny struct {
	Kind      string `gorm:"column:kind;primaryKey"` // user 或 chat。
	AdapterID string `gorm:"column:adapter_id;primaryKey"`
	SubjectID string `gorm:"column:subject_id;primaryKey"`
}

// TableName 指定全局禁止表。
func (GlobalDeny) TableName() string { return "global_deny" }

// PutCommand 保存权限与启用覆盖，保留命令名；调用方负责作用域和权限名校验。
// 三列均为 nil 时在同一事务内删除空行，失败时整体回滚。
func (s *Store) PutCommand(ctx context.Context, row Command) error {
	return s.PutCommands(ctx, []Command{row})
}

// PutCommands 在同一事务内批量保存多条命令的权限与启用覆盖，保留已有命令名。
// 任意记录三列均为 nil 时删除该空行，任一步失败则整批回滚。
func (s *Store) PutCommands(ctx context.Context, rows []Command) error {
	if len(rows) == 0 {
		return nil
	}
	return database.Transaction(ctx, s.db, func(tx *gorm.DB) error {
		for _, item := range rows {
			stored := Command{PluginID: item.PluginID, Scope: item.Scope}
			if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&stored).Error; err != nil {
				return err
			}
			if err := tx.Where(commandKey(item.PluginID, item.Scope)).Take(&stored).Error; err != nil {
				return err
			}
			stored.Permissions, stored.Enabled = item.Permissions, item.Enabled
			if stored.Permissions == nil && stored.Enabled == nil && stored.Names == nil {
				if err := tx.Where(commandKey(item.PluginID, item.Scope)).Delete(&Command{}).Error; err != nil {
					return err
				}
				continue
			}
			if err := tx.Save(&stored).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

// PutCommandNames 只保存命令名覆盖；names 为 nil 时清空该列。
// 三列均为 nil 时在同一事务内删除空行，失败时整体回滚。
func (s *Store) PutCommandNames(ctx context.Context, pluginID, scope string, names [][]string) error {
	return s.updateCommand(ctx, pluginID, scope, func(stored *Command) { stored.Names = names })
}

// updateCommand 在事务内读取当前命令覆盖并保存修改，保留同一记录的其他字段。
func (s *Store) updateCommand(ctx context.Context, pluginID, scope string, update func(*Command)) error {
	return database.Transaction(ctx, s.db, func(tx *gorm.DB) error {
		row := Command{PluginID: pluginID, Scope: scope}
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&row).Error; err != nil {
			return err
		}
		if err := tx.Where(commandKey(pluginID, scope)).Take(&row).Error; err != nil {
			return err
		}
		update(&row)
		if row.Permissions == nil && row.Enabled == nil && row.Names == nil {
			return tx.Where(commandKey(pluginID, scope)).Delete(&Command{}).Error
		}
		return tx.Save(&row).Error
	})
}

// AllCommandNames 读取全部带命令名覆盖的策略行。
func (s *Store) AllCommandNames(ctx context.Context) ([]Command, error) {
	var rows []Command
	err := s.db.WithContext(ctx).Where(clause.Neq{Column: columnNames, Value: nil}).Find(&rows).Error
	return rows, err
}

// Commands 读取插件全部覆盖；排序由策略服务按作用域语义完成。
func (s *Store) Commands(ctx context.Context, pluginID string) ([]Command, error) {
	var rows []Command
	err := s.db.WithContext(ctx).Where(clause.Eq{Column: database.ColumnPluginID, Value: pluginID}).Find(&rows).Error
	return rows, err
}

// AllCommands 一次读出全部组件的命令策略覆盖。
func (s *Store) AllCommands(ctx context.Context) ([]Command, error) {
	var rows []Command
	err := s.db.WithContext(ctx).Find(&rows).Error
	return rows, err
}

// CommandSnapshot 在一个只读事务中检查 subjects 的禁止状态并读取插件覆盖。
// subjects 只包含实际存在的 Actor 与 Target；命中任一禁止时返回 true，无需读取覆盖。
func (s *Store) CommandSnapshot(ctx context.Context, pluginID string, subjects []GlobalDeny) ([]Command, bool, error) {
	var rows []Command
	var denied bool
	err := database.Transaction(ctx, s.db, func(tx *gorm.DB) error {
		// 1. 禁止判定先于策略，全部查询复用事务连接及同一快照。
		for _, subject := range subjects {
			found, err := hasGlobalDeny(tx, subject)
			if err != nil {
				return err
			}
			if found {
				denied = true
				return nil
			}
		}

		// 2. 同一事务读出全部覆盖，交给策略服务计算继承。
		return tx.Where(clause.Eq{Column: database.ColumnPluginID, Value: pluginID}).Find(&rows).Error
	}, &sql.TxOptions{ReadOnly: true})
	return rows, denied, err
}

// AddGlobalDeny 幂等添加禁止记录；调用方负责种类与身份校验。
func (s *Store) AddGlobalDeny(ctx context.Context, row GlobalDeny) error {
	return s.db.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&row).Error
}

// RemoveGlobalDeny 按完整主键幂等移除禁止记录。
func (s *Store) RemoveGlobalDeny(ctx context.Context, row GlobalDeny) error {
	return s.db.WithContext(ctx).Where(globalDenyKey(row)).Delete(&GlobalDeny{}).Error
}

// HasGlobalDeny 查询指定用户或会话是否被禁止。
func (s *Store) HasGlobalDeny(ctx context.Context, row GlobalDeny) (bool, error) {
	return hasGlobalDeny(s.db.WithContext(ctx), row)
}

// GlobalDenies 读取全部禁止记录；排序由策略服务完成。
func (s *Store) GlobalDenies(ctx context.Context) ([]GlobalDeny, error) {
	var rows []GlobalDeny
	err := s.db.WithContext(ctx).Find(&rows).Error
	return rows, err
}

// hasGlobalDeny 按完整禁止记录键查询是否存在全局禁止。
func hasGlobalDeny(db *gorm.DB, row GlobalDeny) (bool, error) {
	var count int64
	err := db.Model(&GlobalDeny{}).Where(globalDenyKey(row)).Count(&count).Error
	return count > 0, err
}

// commandKey 使用显式等值条件匹配组件与作用域，保留零值键的精确语义。
func commandKey(pluginID, scope string) clause.Expression {
	return clause.And(clause.Eq{Column: database.ColumnPluginID, Value: pluginID}, clause.Eq{Column: columnScope, Value: scope})
}

// globalDenyKey 按禁止类型、平台和主体创建精确匹配条件。
func globalDenyKey(row GlobalDeny) clause.Expression {
	return clause.And(clause.Eq{Column: columnDenyKind, Value: row.Kind}, clause.Eq{Column: columnAdapterID, Value: row.AdapterID}, clause.Eq{Column: columnSubjectID, Value: row.SubjectID})
}
