package state

import (
	"context"

	"github.com/AlonaBot/AlonaBot/internal/core/state/button"
	"github.com/AlonaBot/AlonaBot/internal/core/state/chat"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/core/state/conversation"
	"github.com/AlonaBot/AlonaBot/internal/core/state/database"
	"github.com/AlonaBot/AlonaBot/internal/core/state/policy"
	"github.com/AlonaBot/AlonaBot/internal/core/state/schedule"
	"gorm.io/gorm"
)

// PurgeObjects 列出插件实际存在的受管数据或配置表，供管理层确认清理。
func (s *Store) PurgeObjects(ctx context.Context, id string, all bool) ([]string, error) {
	return purgePlugin(s.db.WithContext(ctx), id, all, true)
}

// Uninstall 在一个事务中停用、标记卸载并执行选定范围的状态清理。
// data 清除全部代次与运行数据；all 还清除配置和安装绑定。
func (s *Store) Uninstall(ctx context.Context, id string, data, all bool) error {
	return database.Transaction(ctx, s.db, func(tx *gorm.DB) error {
		// 1. 先解除 Active 外键，数据清理才能删除代次。
		if err := component.DisableForUninstall(tx, id, data || all); err != nil {
			return err
		}

		// 2. 清理其他子包的引用与组件代次，任一步失败均回滚。
		if data || all {
			if _, err := purgePlugin(tx, id, all, false); err != nil {
				return err
			}
		}

		// 3. 依赖记录处理完成后，再删除或保留安装身份。
		return component.FinishUninstall(tx, id, all)
	})
}

// purgePlugin 按外键要求的先后清理各子包的记录；预览时只返回有记录的表名。
func purgePlugin(db *gorm.DB, id string, all, preview bool) ([]string, error) {
	// 1. 存在待恢复的 Journal 时拒绝清理。
	installed, err := component.CheckPurge(db, id)
	if err != nil {
		return nil, err
	}

	// 2. 先清理引用代次的记录，再清理代次；完全清理还包括配置、授权和策略。
	steps := []func(db *gorm.DB, id string, preview bool) ([]string, error){
		component.PurgeReferences,
		button.PurgePlugin,
		conversation.PurgePlugin,
		chat.PurgePluginCursors,
		schedule.PurgePlugin,
		component.PurgeGenerations,
	}
	if all {
		steps = append(steps, component.PurgeConfiguration, policy.PurgePlugin)
	}
	var names []string
	for _, step := range steps {
		tables, err := step(db, id, preview)
		if err != nil {
			return nil, err
		}
		names = append(names, tables...)
	}

	// 3. 聊天目录按 Adapter ID 归属，只随 Adapter 组件清理。
	if installed.Role != component.RoleAdapter {
		return names, nil
	}
	tables, err := chat.PurgeAdapterChats(db, installed.AdapterID, preview)
	if err != nil {
		return nil, err
	}
	return append(names, tables...), nil
}
