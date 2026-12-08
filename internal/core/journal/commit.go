package journal

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/AlonaBot/AlonaBot/internal/core/logging"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/core/supervisor"
)

// Commit 复核持久资源，在元数据事务提交后激活候选，将运行资源交给调用方。
// 提交前失败会 Abort；提交后保留新代次权威，返回实际 Running 与失败原因。
func (o *Orchestrator) Commit(ctx context.Context, r *PreparedCandidate) (*supervisor.Running, error) {
	running, err := o.activateCandidate(ctx, r)
	if err != nil {
		if r.record.Phase != component.JournalCommitted {
			return nil, o.Abort(ctx, r, err)
		}
		slog.Log(context.Background(), logging.LevelCritical, fmt.Sprintf("Failed to activate committed generation %s for component %s during operation %s: %v", r.Generation, r.record.PluginID, r.OpID, err), "plugin_id", r.record.PluginID, "op_id", r.OpID, "generation_id", r.Generation, "kind", r.record.Kind, "phase", component.JournalCommitted, "error", err)
	} else {
		if syncErr := o.opt.Config.SyncSnapshot(context.WithoutCancel(ctx), r.record.PluginID, r.record.ExpectedOld, r.snapshotInput); syncErr != nil {
			err = fmt.Errorf("generation committed; sync config snapshot: %w", syncErr)
			slog.Error(fmt.Sprintf("Failed to synchronize the configuration snapshot for generation %s of component %s: %v", r.Generation, r.record.PluginID, err), "plugin_id", r.record.PluginID, "generation_id", r.Generation, "error", err)
		}
	}
	return running, err
}

// activateCandidate 复核资源并在发出 ACTIVATE 之前原子提交候选。
func (o *Orchestrator) activateCandidate(ctx context.Context, r *PreparedCandidate) (*supervisor.Running, error) {
	// 1. 程序包已在启动前持久化；此处检查引用并同步数据库，避免写打开运行中的程序。
	current, err := o.opt.Store.GetJournal(ctx, r.OpID)
	if err != nil {
		return nil, err
	}
	if current.Phase != component.JournalPrepared {
		return nil, precondition("candidate journal is not prepared")
	}
	if _, err := os.Stat(filepath.Join(current.PackageDir, current.Entrypoint)); err != nil {
		return nil, err
	}
	if current.DatabasePath != "" {
		if err := persistDatabase(current.DatabasePath); err != nil {
			return nil, err
		}
	}
	if _, err := os.Stat(r.pluginDir); err != nil {
		return nil, err
	}

	// 2. Activate 只在回调成功后发送 ACTIVATE，返回值携带激活及失败清理所有权。
	return r.Session.Activate(ctx, func(ctx context.Context) error {
		if err := o.opt.Store.CommitCandidate(ctx, r.OpID, r.record.PluginID, r.record.ExpectedOld, r.Generation); err != nil {
			return err
		}
		r.record.Phase = component.JournalCommitted
		return nil
	})
}
