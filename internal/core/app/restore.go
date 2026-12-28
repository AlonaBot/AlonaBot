package app

import (
	"context"
	"fmt"
	"log/slog"
	"slices"

	"github.com/AlonaBot/AlonaBot/internal/core/host"
	"github.com/AlonaBot/AlonaBot/internal/core/logging"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
)

// recoverStartup 保留待恢复的 Journal 记录并回收候选，记录仍占用运行资源的组件。
func (s *startup) recoverStartup(ctx context.Context) error {
	// 1. 恢复前保留 Journal 记录，后续组件启动据此识别提交与未提交代次。
	recovery, err := s.core.store.Component.Journals(ctx, "")
	if err != nil {
		return err
	}
	s.recovery = recovery

	// 2. 先恢复 Journal，再把仍可能运行的旧进程交给运行状态恢复。
	controller := s.core.assembly.slots
	blocked, err := controller.RecoverJournal(ctx)
	if err != nil {
		return err
	}
	for _, id := range blocked {
		slog.Error(fmt.Sprintf("The previous process of component %s may still be running", id), "plugin_id", id)
	}
	s.blocked, err = controller.RecoverRuntime(ctx, s.installs, blocked)
	return err
}

// restoreInstalled 恢复已启用的适用安装包，按恢复状态决定记录故障或中止启动。
func (s *startup) restoreInstalled(ctx context.Context) error {
	c := s.core
	controller := c.assembly.slots
	for _, install := range s.installs {
		if install.Source == component.DevelopmentSource || install.Uninstalled {
			continue
		}
		enabled, err := c.store.Component.Enabled(ctx, install.PluginID)
		if err != nil {
			return err
		}
		if !enabled {
			continue
		}

		if slices.Contains(s.blocked, install.PluginID) {
			continue
		}
		active, err := c.store.Component.Active(ctx, install.PluginID)
		if err != nil {
			return err
		}
		// 已提交的 Active Journal 继续保留恢复失败诊断，未完成的 Journal 另行阻止休眠水合。
		recovering, unfinished := false, false
		for _, record := range s.recovery {
			if record.PluginID != install.PluginID || record.Phase == component.JournalCleaned {
				continue
			}
			unfinished = unfinished || record.Unfinished()
			if record.Phase != component.JournalCommitted || record.NewGeneration == active {
				recovering = true
			}
		}
		if recovering && active == "" {
			continue // 首装未提交时保留未激活状态。
		}
		if install.UsesRouteSnapshot() && active != "" && !unfinished {
			status, err := c.store.Component.RuntimeStatus(ctx, install.PluginID)
			if err != nil {
				return err
			}
			if status.State == component.RuntimeSuspended {
				kept, err := controller.RestoreSuspended(ctx, install)
				if err != nil {
					slog.Error(fmt.Sprintf("Failed to restore suspended component %s: %v", install.PluginID, err), "plugin_id", install.PluginID, "generation_id", active, "error", err)
					continue
				}
				if kept {
					continue
				}
			}
		}
		recoverFailure := recovering || active != "" && install.UsesRouteSnapshot()
		err = controller.Restore(ctx, install, recoverFailure)
		if err != nil && install.Role == component.RoleWebUI && install.Entrypoint == "" {
			slog.Error(fmt.Sprintf("Failed to restore WebUI component %s: %v", install.PluginID, err), "plugin_id", install.PluginID, "error", err)
			continue
		}
		if err != nil && recoverFailure {
			slog.Log(context.Background(), logging.LevelCritical, fmt.Sprintf("Failed to recover committed generation %s of component %s: %v", active, install.PluginID, err), "plugin_id", install.PluginID, "generation_id", active, "error", err)
			continue
		}
		if err != nil && s.configuredAdapters[install.PluginID] {
			slog.Error(fmt.Sprintf("Failed to start configured adapter component %s: %v", install.PluginID, err), "plugin_id", install.PluginID, "error", err)
			continue
		}
		if err != nil && controller.Registry.State(install.PluginID) != host.StateDegraded.String() {
			return fmt.Errorf("start %s: %w", install.PluginID, err)
		}
	}
	return nil
}
