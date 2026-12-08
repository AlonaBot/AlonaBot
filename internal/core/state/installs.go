package state

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	"github.com/AlonaBot/AlonaBot/internal/core/state/button"
	"github.com/AlonaBot/AlonaBot/internal/core/state/chat"
	"github.com/AlonaBot/AlonaBot/internal/core/state/conversation"
	"github.com/AlonaBot/AlonaBot/internal/core/state/database"
	"github.com/AlonaBot/AlonaBot/internal/core/state/policy"
	"github.com/AlonaBot/AlonaBot/internal/core/state/schedule"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	// DevelopmentSource 标记由 Core 运行描述启动的开发组件。
	DevelopmentSource = "dev"
	// DevelopmentGenerationPrefix 区分开发组件代次与安装包代次。
	DevelopmentGenerationPrefix = "dev:"
	columnGenerationID          = "generation_id"
	columnInstallSeq            = "install_seq"
)

// LockPlugin 串行化同一插件的管理操作（install/enable/disable/reload/update/rollback/uninstall），
// 返回解锁函数；不同插件互不阻塞，也不影响普通 Handler。
func (s *Store) LockPlugin(pluginID string) (unlock func()) {
	s.mu.Lock()
	m, ok := s.pluginM[pluginID]
	if !ok {
		m = &sync.Mutex{}
		s.pluginM[pluginID] = m
	}
	s.mu.Unlock()
	m.Lock()
	return m.Unlock
}

// Role 标记可信安装记录中的进程角色。
type Role = manifest.Role

const (
	// RolePlugin 指定插件进程。
	RolePlugin Role = manifest.RolePlugin
	// RoleAdapter 指定承载平台账号实例的 Adapter 进程。
	RoleAdapter Role = manifest.RoleAdapter
	// RoleAgent 指定全局唯一的 Agent 组件。
	RoleAgent Role = manifest.RoleAgent
	// RoleWebUI 指定全局唯一的静态管理界面组件。
	RoleWebUI Role = manifest.RoleWebUI
)

// Install 保存组件身份、来源绑定、版本约束与卸载保留状态。
type Install struct {
	Role           Role   `gorm:"column:role"`                 // 必填的安装角色
	AdapterID      string `gorm:"column:adapter_id"`           // RoleAdapter 必填的平台类型
	PluginID       string `gorm:"column:plugin_id;primaryKey"` // 插件 ID，主键
	Source         string `gorm:"column:source"`               // 安装来源（库模式为 dev）
	Entrypoint     string `gorm:"column:entrypoint"`           // 入口可执行文件的路径
	BuildDigest    []byte `gorm:"column:build_digest"`         // 安装时已验证的归档摘要，经启动上下文交给 SDK 回显
	Version        string `gorm:"column:version"`
	PublisherKeyID string `gorm:"column:publisher_key_id"` // 历史发布者指纹；新安装与成功更新或重装后为空串。
	Pin            string `gorm:"column:pin"`              // 空串表示允许所有版本。
	Uninstalled    bool   `gorm:"column:uninstalled"`      // 保留数据与来源绑定的已卸载记录。
}

// AddInstall 登记安装记录，install_seq 按登记顺序递增（first-wins 的依据）。
// Role 必须明确指定；Adapter 按 adapter_id 唯一，Agent 与 WebUI 各自全局唯一。
// 同来源、同身份的已卸载记录可以重装，保留启用状态行与代次并刷新安装顺序。
func (s *Store) AddInstall(ctx context.Context, in Install) error {
	// 1. 校验安装角色与 Adapter 的必填身份。
	if in.Role != RolePlugin && in.Role != RoleAdapter && in.Role != RoleAgent && in.Role != RoleWebUI {
		return fmt.Errorf("invalid installation role %q", in.Role)
	}
	if in.Role == RoleAdapter && in.AdapterID == "" {
		return errors.New("adapter installation requires adapter_id")
	}

	return database.Transaction(ctx, s.db, func(tx *gorm.DB) error {
		// 2. 在单连接事务内核对平台类型唯一性，确认允许新装或以原绑定重装。
		var rows []installation
		if err := tx.Find(&rows).Error; err != nil {
			return err
		}
		var previous *installation
		for i := range rows {
			row := &rows[i]
			if row.PluginID == in.PluginID {
				if !row.Uninstalled {
					return fmt.Errorf("component %s is already installed", in.PluginID)
				}
				if row.Source != in.Source || row.Role != in.Role || row.AdapterID != in.AdapterID {
					return fmt.Errorf("component %s installation binding differs", in.PluginID)
				}
				previous = row
			}
			if !row.Uninstalled && row.Role == in.Role && (in.Role == RoleAgent || in.Role == RoleWebUI || (in.Role == RoleAdapter && row.AdapterID == in.AdapterID)) {
				return fmt.Errorf("component %s of role %s is already installed", row.PluginID, in.Role)
			}
		}

		// 3. 分配新的安装顺序，重装保留启用状态、代次和组件固定设置。
		var last installation
		err := tx.Order(clause.OrderByColumn{Column: clause.Column{Name: columnInstallSeq}, Desc: true}).Take(&last).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		sequence := last.InstallSeq + 1
		if previous != nil {
			in.Pin = previous.Pin
			previous.Install, previous.InstallSeq = in, sequence
			return tx.Save(previous).Error
		}

		// 4. 首装同时创建安装记录、启用状态和需要跟踪的运行状态。
		row := installation{Install: in, InstallSeq: sequence, CreatedAt: time.Now().UnixMilli()}
		if err := tx.Create(&row).Error; err != nil {
			return err
		}
		if err := tx.Create(&pluginState{PluginID: in.PluginID}).Error; err != nil {
			return err
		}
		if in.Role == RolePlugin || in.Role == RoleAgent {
			return tx.Create(&pluginRuntime{PluginID: in.PluginID, RuntimeStatus: stoppedRuntime("installed")}).Error
		}
		return nil
	})
}

// GetInstall 读取安装记录。
func (s *Store) GetInstall(ctx context.Context, pluginID string) (Install, error) {
	var row installation
	err := s.db.WithContext(ctx).Where(clause.Eq{Column: clause.PrimaryColumn, Value: pluginID}).Take(&row).Error
	row.PluginID = pluginID
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return row.Install, fmt.Errorf("plugin %s: %w", pluginID, database.ErrNotFound)
	}
	return row.Install, err
}

type installation struct {
	Install    `gorm:"embedded"`
	InstallSeq int64 `gorm:"column:install_seq"`
	CreatedAt  int64 `gorm:"column:created_at;autoCreateTime:false"` // 毫秒，由调用方显式赋值
}

// TableName 返回已安装组件使用的表名。
func (installation) TableName() string { return "install" }

// Installs 按安装顺序读取全部记录，供启动装配与身份冲突检查使用。
func (s *Store) Installs(ctx context.Context) ([]Install, error) {
	var rows []installation
	if err := s.db.WithContext(ctx).Order(clause.OrderByColumn{Column: clause.Column{Name: columnInstallSeq}}).Find(&rows).Error; err != nil {
		return nil, err
	}
	installs := make([]Install, 0, len(rows))
	for _, row := range rows {
		installs = append(installs, row.Install)
	}
	return installs, nil
}

// SetDevBuild 刷新已存在的 dev 安装记录的版本与摘要，保留身份、安装顺序、启用状态与代次。
// 记录不存在时返回 database.ErrNotFound，来源不同返回错误。
func (s *Store) SetDevBuild(ctx context.Context, pluginID, version string, digest []byte) error {
	return database.Transaction(ctx, s.db, func(tx *gorm.DB) error {
		var row installation
		err := tx.Where(clause.Eq{Column: clause.PrimaryColumn, Value: pluginID}).Take(&row).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return fmt.Errorf("plugin %s: %w", pluginID, database.ErrNotFound)
		}
		if err != nil {
			return err
		}
		if row.Source != DevelopmentSource {
			return fmt.Errorf("plugin %s has source %q, expected dev", pluginID, row.Source)
		}
		row.BuildDigest = digest
		row.Version = version
		return tx.Save(&row).Error
	})
}

// SetPin 保存允许更新到的精确版本；空串解除固定。
func (s *Store) SetPin(ctx context.Context, id, version string) error {
	return database.Transaction(ctx, s.db, func(tx *gorm.DB) error {
		var row installation
		if err := tx.Where(clause.Eq{Column: clause.PrimaryColumn, Value: id}).Take(&row).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return database.ErrNotFound
			}
			return err
		}
		row.Pin = version
		return tx.Save(&row).Error
	})
}

// SetPublisherKeyID 写入历史发布者指纹；空串清除记录。
func (s *Store) SetPublisherKeyID(ctx context.Context, id, key string) error {
	return database.Transaction(ctx, s.db, func(tx *gorm.DB) error {
		result := tx.Model(&installation{}).Where(clause.Eq{Column: clause.PrimaryColumn, Value: id}).Update("publisher_key_id", key)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return database.ErrNotFound
		}
		return nil
	})
}

// cleanupObject 清除一组卸载记录，预览时仅返回有记录的表名。
type cleanupObject func(db *gorm.DB, preview bool) ([]string, error)

// cleanupRows 将组件表的删除条件复用于清理预览。
func cleanupRows(model interface{ TableName() string }, condition clause.Expression) cleanupObject {
	return func(db *gorm.DB, preview bool) ([]string, error) {
		if !preview {
			return nil, db.Where(condition).Delete(model).Error
		}
		var count int64
		if err := db.Model(model).Where(condition).Count(&count).Error; err != nil || count == 0 {
			return nil, err
		}
		return []string{model.TableName()}, nil
	}
}

// cleanupObjects 集中列出卸载清理对象；数据与配置的删除、预览使用同一份清单。
func cleanupObjects(db *gorm.DB, id string, all bool) ([]cleanupObject, error) {
	// 1. 读取本组件的代次和 Journal；发现待恢复操作时拒绝清理。
	owned := clause.Eq{Column: database.ColumnPluginID, Value: id}
	var generations []generation
	if err := db.Where(owned).Find(&generations).Error; err != nil {
		return nil, err
	}
	var journals []journalRecord
	if err := db.Where(owned).Find(&journals).Error; err != nil {
		return nil, err
	}
	for _, record := range journals {
		if record.Unfinished() {
			return nil, journalPrecondition("candidate operation " + record.OpID + " requires recovery before purge")
		}
	}

	// 2. 收集运行关联和角色专属对象，代次引用排在代次本身之前。
	objects := []cleanupObject{
		cleanupRows(&activeConfig{}, owned),
		cleanupRows(&ConfigOperation{}, owned),
		cleanupRows(&ConfigRevision{}, owned),
		cleanupRows(&journalRecord{}, owned),
		cleanupRows(&routeSnapshotRecord{}, owned),
		func(db *gorm.DB, preview bool) ([]string, error) { return button.PurgePlugin(db, id, preview) },
		func(db *gorm.DB, preview bool) ([]string, error) { return conversation.PurgePlugin(db, id, preview) },
		func(db *gorm.DB, preview bool) ([]string, error) { return chat.PurgePluginCursors(db, id, preview) },
		func(db *gorm.DB, preview bool) ([]string, error) { return schedule.PurgePlugin(db, id, preview) },
	}
	var installed installation
	if err := db.Where(owned).Take(&installed).Error; err != nil {
		return nil, err
	}
	if installed.Role == RoleAdapter {
		objects = append(objects, func(db *gorm.DB, preview bool) ([]string, error) {
			return chat.PurgeAdapterChats(db, installed.AdapterID, preview)
		})
	}

	for _, row := range generations {
		objects = append(objects, cleanupRows(&generationSecretPath{}, clause.Eq{Column: columnGenerationID, Value: row.GenerationID}))
	}
	objects = append(objects, cleanupRows(&generation{}, owned))

	// 3. 完全清理还纳入保留的配置、秘密与权限。
	if all {
		objects = append(objects, cleanupRows(&pendingConfig{}, owned), cleanupRows(&Secret{}, owned),
			func(db *gorm.DB, preview bool) ([]string, error) { return policy.PurgePlugin(db, id, preview) },
			cleanupRows(&adapterPermission{}, owned), cleanupRows(&adapterRestriction{}, owned))
	}
	return objects, nil
}

// PurgeObjects 列出插件实际存在的受管数据或配置表，供管理层确认清理。
func (s *Store) PurgeObjects(ctx context.Context, id string, all bool) ([]string, error) {
	objects, err := cleanupObjects(s.db.WithContext(ctx), id, all)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, object := range objects {
		tables, err := object(s.db.WithContext(ctx), true)
		if err != nil {
			return nil, err
		}
		names = append(names, tables...)
	}
	return names, nil
}

// Uninstall 在一个事务中停用、标记卸载并执行选定范围的状态清理。
// data 清除全部代次与运行数据；all 还清除配置和安装绑定。
func (s *Store) Uninstall(ctx context.Context, id string, data, all bool) error {
	return database.Transaction(ctx, s.db, func(tx *gorm.DB) error {
		// 1. 在事务内停用组件；清理数据时先解除 Active 引用。
		var installed installation
		if err := tx.Where(clause.Eq{Column: clause.PrimaryColumn, Value: id}).Take(&installed).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return database.ErrNotFound
			}
			return err
		}
		var current pluginState
		if err := tx.Where(clause.Eq{Column: clause.PrimaryColumn, Value: id}).Take(&current).Error; err != nil {
			return err
		}

		current.Enabled = false
		if data || all {
			current.ActiveGeneration = sql.NullString{}
		}
		if err := tx.Save(&current).Error; err != nil {
			return err
		}

		// 2. 按选定范围清理状态对象，保留任何失败并回滚事务。
		if data || all {
			objects, err := cleanupObjects(tx, id, all)
			if err != nil {
				return err
			}
			for _, object := range objects {
				if _, err := object(tx, false); err != nil {
					return err
				}
			}
		}

		// 3. 完全清理删除安装身份；其余模式保留安装记录并标记已卸载。
		if all {
			if err := tx.Delete(&pluginRuntime{PluginID: id}).Error; err != nil {
				return err
			}
			if err := tx.Delete(&current).Error; err != nil {
				return err
			}
			return tx.Delete(&installed).Error
		}

		if installed.Role == RolePlugin || installed.Role == RoleAgent {
			if err := tx.Model(&pluginRuntime{PluginID: id}).Select("*").Updates(stoppedRuntime("uninstalled")).Error; err != nil {
				return err
			}
		}
		installed.Uninstalled = true
		return tx.Save(&installed).Error
	})
}
