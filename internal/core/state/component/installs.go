package component

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	"github.com/AlonaBot/AlonaBot/internal/core/state/database"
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

// AgentID 只读取当前唯一的 Agent 身份，没有安装时返回空串。
func (s *Store) AgentID(ctx context.Context) (string, error) {
	var row installation
	err := s.db.WithContext(ctx).Select(database.ColumnPluginID).Where(&installation{Install: Install{Role: RoleAgent}}, "Role", "Uninstalled").Find(&row).Error
	return row.PluginID, err
}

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

// ReplaceProgram 替换已安装组件的程序身份；来源、pin、安装顺序、启用状态与 Active 保持不变。
func (s *Store) ReplaceProgram(ctx context.Context, pluginID, version, entrypoint, publisherKeyID string, buildDigest []byte) error {
	return database.Transaction(ctx, s.db, func(tx *gorm.DB) error {
		var installed installation
		if err := tx.Where(clause.Eq{Column: clause.PrimaryColumn, Value: pluginID}).Take(&installed).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return database.ErrNotFound
			}
			return err
		}
		if installed.Source == DevelopmentSource {
			return fmt.Errorf("development component %s cannot replace its installed program", pluginID)
		}
		installed.Version, installed.Entrypoint = version, entrypoint
		installed.PublisherKeyID, installed.BuildDigest = publisherKeyID, buildDigest
		return tx.Save(&installed).Error
	})
}

// CheckInstalled 核对事务内的安装记录；缺记录时返回 database.ErrNotFound。
func CheckInstalled(tx *gorm.DB, id string) error {
	var installed installation
	err := tx.Where(clause.Eq{Column: clause.PrimaryColumn, Value: id}).Take(&installed).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return database.ErrNotFound
	}
	return err
}
