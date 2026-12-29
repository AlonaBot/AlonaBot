package journal

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/AlonaBot/AlonaBot/internal/core/candidate"
	"github.com/AlonaBot/AlonaBot/internal/core/config"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
)

// Abort 记录失败，确认候选退出后清理本操作的资源，再按原运行状态恢复旧版。
// 请求取消后仍完成清理与恢复；返回值保留 cause 及本次清理、恢复的全部错误。
func (o *Orchestrator) Abort(ctx context.Context, r *PreparedCandidate, cause error) error {
	ctx = context.WithoutCancel(ctx)
	if r.cause == nil {
		r.cause = cause
	} else if cause != nil {
		cause = errors.Join(r.cause, cause)
	} else {
		cause = r.cause
	}
	current, err := o.opt.Store.GetJournal(ctx, r.OpID)
	if err != nil {
		return errors.Join(cause, err)
	}
	if current.Phase == component.JournalCleaned {
		return cause
	}
	if current.Phase == component.JournalCommitted {
		return errors.Join(cause, precondition("cannot abort a committed candidate"))
	}

	// 1. 元数据失败也先关闭候选，防止未提交进程继续占有写入资源。
	markErr := o.save(ctx, r, component.JournalFailed)
	if cause != nil {
		slog.Error(fmt.Sprintf("Aborted operation %s for component %s during candidate preparation: %v", r.OpID, r.record.PluginID, cause), "op_id", r.OpID, "plugin_id", r.record.PluginID, "kind", r.record.Kind, "phase", component.JournalFailed, "error", cause)
	}
	if r.Session != nil {
		if err := r.Session.Close(); err != nil {
			return errors.Join(cause, markErr, err)
		}
		r.Session = nil
		r.record.SessionID = nil
	}
	if markErr != nil {
		return errors.Join(cause, markErr)
	}
	if err := o.save(ctx, r, component.JournalFailed); err != nil {
		return errors.Join(cause, err)
	}

	// 2. 停止失败的旧进程树仍须由原 Stop 路径确认退出；取不到 runtime.lock 时直接返回，保留候选的代次和程序包。
	if r.stopAttempted && !r.oldStopped {
		if err := o.opt.Stop(ctx, r.record.PluginID, stopReason(OperationType(r.record.Kind))); err != nil {
			return errors.Join(cause, err)
		}
		r.oldStopped = true
	}
	if r.oldStopped && !r.resumed {
		if err := checkRuntime(r.pluginDir); err != nil {
			return errors.Join(cause, err)
		}
	}
	active, err := o.opt.Store.Active(ctx, r.record.PluginID)
	if err != nil {
		return errors.Join(cause, err)
	}
	if active == r.Generation {
		return errors.Join(cause, component.ErrStaleGeneration)
	}

	// 3. 清理不越过其他操作、已提交代次或 Pending 的有效引用。
	// 并发提交可能已切换权威；只丢弃本候选，Resume 按当前 Active 建立新 Session。
	cleanupErr := o.discardGeneration(ctx, r)
	if cleanupErr == nil {
		cleanupErr = o.discardPackage(ctx, r)
	}
	// 文件清理失败也继续恢复旧版本；此时新旧进程树的退出和系统锁均已核对。
	var resumeErr error
	if r.oldStopped && r.record.WasRunning && !r.resumed && r.record.Kind != component.JournalFirstInstall {
		resumeErr = o.opt.Resume(ctx, r.record.PluginID)
		if resumeErr == nil {
			r.resumed = true
		}
	}
	if err := errors.Join(cleanupErr, resumeErr); err != nil {
		slog.Error(fmt.Sprintf("Failed to clean up or recover operation %s for component %s: %v", r.OpID, r.record.PluginID, err), "op_id", r.OpID, "plugin_id", r.record.PluginID, "kind", r.record.Kind, "phase", component.JournalFailed, "error", err)
		return errors.Join(cause, err)
	}
	r.record.PackageDir = ""
	if err := o.save(ctx, r, component.JournalCleaned); err != nil {
		return errors.Join(cause, err)
	}
	return cause
}

// discardGeneration 解除本操作的代次引用并回收数据库及未受保护的 secret。
func (o *Orchestrator) discardGeneration(ctx context.Context, r *PreparedCandidate) error {
	if !r.generationOwned && r.Database == nil {
		return nil
	}

	// 1. 从其他未清理的 Journal 检查代次和数据库引用，仍有引用时禁止回收。
	records, err := o.opt.Store.Journals(ctx, "")
	if err != nil {
		return err
	}
	for _, record := range records {
		if record.OpID == r.OpID || record.Phase == component.JournalCleaned {
			continue
		}
		if record.NewGeneration == r.Generation || record.ExpectedOld == r.Generation || r.record.DatabasePath != "" && record.DatabasePath == r.record.DatabasePath {
			return precondition("candidate resources are referenced by journal " + record.OpID)
		}
	}

	// 2. 回收本操作的候选资源；无数据库时直接清理状态库代次及秘密引用。
	if r.Database != nil {
		if err := candidate.Discard(ctx, o.opt.Store, o.opt.Secrets, r.Database); err != nil {
			return err
		}
	} else {
		// NONE 后端只有代次和 secret 引用。
		if err := o.opt.Store.DeleteCandidateGeneration(ctx, r.record.PluginID, r.Generation); err != nil {
			return err
		}
		if err := o.opt.Secrets.CollectGenerationSnapshots(ctx, r.record.PluginID, filepath.Join(r.pluginDir, config.SnapshotFile)); err != nil {
			return err
		}
	}

	// 3. 资源清理成功后解除 Journal 的所有权并记录失败状态。
	r.generationOwned = false
	r.Database = nil
	r.record.DatabasePath = ""
	return o.save(ctx, r, component.JournalFailed)
}

// discardPackage 回收本次移动且未被安装记录或其他 Journal 引用的程序包。
func (o *Orchestrator) discardPackage(ctx context.Context, r *PreparedCandidate) error {
	if !r.record.OwnsPackage {
		return nil
	}

	// 1. 用 Journal 中的包目录名定位当前 data_dir 下的程序包。
	// Journal 中的历史绝对路径只取包目录身份，清理始终定位当前 data_dir。
	directory, err := filepath.Abs(filepath.Join(o.opt.DataDir, "packages", r.record.PluginID, filepath.Base(r.record.PackageDir)))
	if err != nil {
		return err
	}

	// 2. 查找安装和其他未清理的 Journal 是否仍持有该目录。
	installs, err := o.opt.Store.Installs(ctx)
	if err != nil {
		return err
	}
	protected := false
	for _, in := range installs {
		if in.Source == component.DevelopmentSource {
			continue
		}
		installed, err := o.installedPackage(in)
		if err != nil {
			return err
		}
		if installed == directory {
			protected = true
		}
	}

	records, err := o.opt.Store.Journals(ctx, "")
	if err != nil {
		return err
	}
	for _, record := range records {
		if record.OpID != r.OpID && record.Phase != component.JournalCleaned && record.PluginID == r.record.PluginID && record.PackageDir != "" && filepath.Base(record.PackageDir) == filepath.Base(directory) {
			protected = true
		}
	}

	// 3. 删除无人引用的目录。目录受保护或删除成功后，清除本操作的包引用。
	if !protected {
		if err := os.RemoveAll(directory); err != nil {
			return fmt.Errorf("remove candidate package: %w", err)
		}
	}

	r.record.OwnsPackage = false
	r.record.PackageDir = ""
	return o.save(ctx, r, component.JournalFailed)
}
