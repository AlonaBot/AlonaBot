package journal

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"

	"github.com/AlonaBot/AlonaBot/internal/core/candidate"
	"github.com/AlonaBot/AlonaBot/internal/core/process"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/core/state/database"
	"github.com/AlonaBot/AlonaBot/internal/shared/oslock"
)

// Recover 在 Core 持锁且尚未启动组件时清理全部未提交操作。
// committed 只由正常启动流程按 Active 恢复；取不到 runtime.lock 时保留操作和资源，
// blocked 返回持锁插件，调用方跳过启动并通过管理服务呈现 Degraded。
func (o *Orchestrator) Recover(ctx context.Context) (blocked []string, err error) {
	records, err := o.opt.Store.Journals(ctx, "")
	if err != nil {
		return nil, err
	}
	var failures []error
	for _, record := range records {
		if !record.Unfinished() {
			continue
		}
		if slices.Contains(blocked, record.PluginID) {
			continue
		}
		if o.opt.Blocked != nil && o.opt.Blocked(record.PluginID) {
			blocked = append(blocked, record.PluginID)
			continue
		}
		if err := o.recoverOperation(ctx, record); err != nil {
			if errors.Is(err, oslock.ErrLocked) {
				blocked = append(blocked, record.PluginID)
				continue
			}
			slog.Error(fmt.Sprintf("Failed to recover operation %s for component %s in phase %s: %v", record.OpID, record.PluginID, record.Phase, err), "plugin_id", record.PluginID, "op_id", record.OpID, "phase", record.Phase, "error", err)
			failures = append(failures, fmt.Errorf("recover plugin %s operation %s: %w", record.PluginID, record.OpID, err))
		}
	}
	return blocked, errors.Join(failures...)
}

// recoverOperation 持系统锁回收持久记录指向的未提交资源。
func (o *Orchestrator) recoverOperation(ctx context.Context, record component.Journal) (err error) {
	unlockState := o.opt.Store.LockPlugin(record.PluginID)
	defer unlockState()

	// 1. 只按状态库身份定位资源，清理全程持跨代次系统锁，防止旧写入者与回收重叠。
	switch record.Phase {
	case component.JournalStarted, component.JournalStoppedOld, component.JournalCandidateReady, component.JournalPrepared, component.JournalFailed:
	default:
		return precondition("unknown journal recovery phase: " + record.Phase)
	}
	if record.NewGeneration == "." || record.NewGeneration == ".." || filepath.Base(record.NewGeneration) != record.NewGeneration {
		return precondition("journal generation is not a path segment")
	}
	pluginDir, err := filepath.Abs(filepath.Join(o.opt.DataDir, "plugins", record.PluginID))
	if err != nil {
		return err
	}
	if err := os.MkdirAll(pluginDir, 0o700); err != nil {
		return err
	}
	lock, err := process.LockRuntime(pluginDir)
	if errors.Is(err, oslock.ErrLocked) {
		return fmt.Errorf("old process may still be running: %w", err)
	}
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, lock.Unlock()) }()
	active, err := o.opt.Store.Active(ctx, record.PluginID)
	if err != nil {
		return err
	}
	if active == record.NewGeneration {
		return precondition("uncommitted journal points to the active generation")
	}
	pending, err := o.opt.Store.GetPendingConfig(ctx, record.PluginID)
	if err != nil && !errors.Is(err, database.ErrNotFound) {
		return err
	}
	if err == nil && pending.BaseGeneration == record.NewGeneration {
		return precondition("candidate generation is referenced by pending config")
	}

	// 2. started 也可能已创建目录但尚未登记数据库路径；代次 ID 足以确定候选清理范围。
	r := &PreparedCandidate{OpID: record.OpID, Generation: record.NewGeneration, record: record, pluginDir: pluginDir, generationOwned: true,
		Database: &candidate.Prepared{PluginID: record.PluginID, Generation: record.NewGeneration,
			DatabasePath: candidate.DatabasePath(pluginDir, record.NewGeneration)}}
	if err := o.save(ctx, r, component.JournalFailed); err != nil {
		return err
	}
	if err := o.discardGeneration(ctx, r); err != nil {
		return err
	}
	if err := o.discardPackage(ctx, r); err != nil {
		return err
	}
	r.record.SessionID = nil
	r.record.PackageDir = ""
	return o.save(ctx, r, component.JournalCleaned)
}
