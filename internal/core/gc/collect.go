// Package gc 按状态库引用回收代次目录、程序包与不可变 secret。
//
// Collect 保护 Active、最近三个已提交代次、Pending 和未完成 Journal。
// 调用方在 Core 持锁且管理操作串行化时调用；恢复操作完成前仍有 Journal 引用的资源持续保留。
// 备份与恢复步骤见 https://alonabot.github.io/docs/usage/manage#备份与恢复。
package gc

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/AlonaBot/AlonaBot/internal/core/candidate"
	"github.com/AlonaBot/AlonaBot/internal/core/config"
	"github.com/AlonaBot/AlonaBot/internal/core/packages"
	"github.com/AlonaBot/AlonaBot/internal/core/secret"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/core/state/database"
)

// Collect 删除无人引用的代次、程序包和 secret；返回已删除的文件系统路径及完整错误。
// 调用方须串行化管理操作；本函数另持逐插件状态锁，保护引用读取与删除的顺序。
func Collect(ctx context.Context, st *state.Store, secrets *secret.Store, packagesDir string) (removed []string, err error) {
	packagesDir, err = filepath.Abs(packagesDir)
	if err != nil {
		return nil, err
	}

	// 已删除资源都位于 packagesDir 的父目录下；返回时一并记录部分成功的结果。
	defer func() {
		if len(removed) > 0 {
			slog.Info(fmt.Sprintf("Removed %d unreferenced resources", len(removed)), "count", len(removed))
		}
		for _, path := range removed {
			relative := strings.TrimPrefix(path, filepath.Dir(packagesDir))
			relative = strings.TrimPrefix(relative, string(filepath.Separator))
			slog.Debug(fmt.Sprintf("Removed unreferenced resource %s", relative), "path", path)
		}
	}()

	// 1. 逐个清理安装记录下的未引用资源，并记录存在安装记录的目录。
	installs, err := st.Component.Installs(ctx)
	if err != nil {
		return nil, err
	}
	installed := make(map[string]bool, len(installs))
	for _, in := range installs {
		installed[in.PluginID] = true
		unlock := st.Component.LockPlugin(in.PluginID)
		paths, collectErr := collectPlugin(ctx, st, secrets, packagesDir, in)
		unlock()
		removed = append(removed, paths...)
		if collectErr != nil {
			return removed, fmt.Errorf("collect plugin %s: %w", in.PluginID, collectErr)
		}
	}

	// 2. 清理无安装记录的程序包目录；前一步的结果在目录读取失败时仍返回。
	entries, err := os.ReadDir(packagesDir)
	if errors.Is(err, os.ErrNotExist) {
		return removed, nil
	}
	if err != nil {
		return removed, err
	}
	for _, entry := range entries {
		if !entry.IsDir() || installed[entry.Name()] {
			continue
		}
		// purge 同事务移除安装及其引用；外键保证孤立目录没有 Pending 或 Journal 引用。
		unlock := st.Component.LockPlugin(entry.Name())
		paths, collectErr := removeChildren(ctx, filepath.Join(packagesDir, entry.Name()), func(string) bool { return false })
		unlock()
		removed = append(removed, paths...)
		if collectErr != nil {
			return removed, fmt.Errorf("collect uninstalled plugin %s: %w", entry.Name(), collectErr)
		}
	}
	return removed, nil
}

// collectPlugin 回收一个组件不再被状态引用的代次、程序包及 secret，返回已删除路径和遇到的错误。
func collectPlugin(ctx context.Context, st *state.Store, secrets *secret.Store, packagesDir string, in component.Install) (removed []string, err error) {
	// 1. 在任何删除之前收集保护快照与程序引用，Pending 同时保护其基线和独立 secret。
	ids, err := st.Component.ReferencedGenerations(ctx, in.PluginID)
	if err != nil {
		return nil, err
	}
	snapshots, err := st.Component.PluginGenerationConfigs(ctx, in.PluginID)
	if err != nil {
		return nil, err
	}
	protected := make([][]byte, 0, len(ids)+1)
	configSnapshots, err := st.Component.ConfigProtectedSnapshots(ctx, in.PluginID)
	if err != nil {
		return nil, err
	}
	protected = append(protected, configSnapshots...)
	for _, id := range ids {
		if snapshot, found := snapshots[id]; found {
			protected = append(protected, []byte(snapshot))
		}
	}
	pending, err := st.Component.GetPendingConfig(ctx, in.PluginID)
	if err != nil && !errors.Is(err, database.ErrNotFound) {
		return nil, err
	}
	if err == nil {
		protected = append(protected, []byte(pending.ConfigJSON))
	}
	programs := make(map[string]bool)
	if in.Source != component.DevelopmentSource {
		if hex.EncodedLen(len(in.BuildDigest)) < packages.DigestPrefixLength {
			return nil, fmt.Errorf("installed build digest is invalid")
		}
		programs[packages.DirectoryName(in.Version, in.BuildDigest)] = true
	}
	operations, err := st.Component.Journals(ctx, in.PluginID)
	if err != nil {
		return nil, err
	}
	for _, operation := range operations {
		unfinished := operation.Unfinished()
		if operation.PackageDir != "" && (unfinished || operation.Phase == component.JournalCommitted && slices.Contains(ids, operation.NewGeneration)) {
			// 包目录名是持久身份，data_dir 迁移后仍在当前 packages 下保护。
			programs[filepath.Base(operation.PackageDir)] = true
		}
	}

	// 2. 事务先解除无人引用的元数据，再删除目录；文件删除失败留下可再次回收的残留。
	for id := range snapshots {
		if slices.Contains(ids, id) {
			continue
		}
		if err := st.DeleteUnreferencedGeneration(ctx, in.PluginID, id); err != nil {
			return removed, err
		}
	}
	generationDir := filepath.Join(filepath.Dir(packagesDir), "plugins", in.PluginID, candidate.GenerationsDirectory)
	paths, err := removeChildren(ctx, generationDir, func(path string) bool { return slices.Contains(ids, filepath.Base(path)) })
	removed = append(removed, paths...)
	if err != nil {
		return removed, err
	}
	paths, err = removeChildren(ctx, filepath.Join(packagesDir, in.PluginID), func(path string) bool { return programs[filepath.Base(path)] })
	removed = append(removed, paths...)
	if err != nil {
		return removed, err
	}

	// 3. 文件清理成功后回收 secret，日志只记录数量，避免暴露引用或秘密值。
	snapshotPath := filepath.Join(filepath.Dir(packagesDir), "plugins", in.PluginID, config.SnapshotFile)
	count, err := secrets.Collect(ctx, in.PluginID, protected, snapshotPath)
	if count != 0 {
		slog.Info(fmt.Sprintf("Removed %d unreferenced secrets for component %s", count, in.PluginID), "plugin_id", in.PluginID, "count", count)
	}
	return removed, err
}

// removeChildren 删除目录中未受保护的子项，失败时保留已删除的路径与错误。
func removeChildren(ctx context.Context, parent string, protected func(string) bool) (removed []string, err error) {
	entries, err := os.ReadDir(parent)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return removed, err
		}
		path := filepath.Join(parent, entry.Name())
		if protected(path) {
			continue
		}
		if err := os.RemoveAll(path); err != nil {
			return removed, err
		}
		removed = append(removed, path)
	}
	return removed, nil
}
