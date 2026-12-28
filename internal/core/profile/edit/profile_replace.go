package edit

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/AlonaBot/AlonaBot/internal/core/config"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/core/state/database"
	"github.com/AlonaBot/AlonaBot/internal/shared/logscope"
)

// profileReplacement 保留同一管理员请求的基础配置候选和待恢复草稿。
type profileReplacement struct {
	grant     string
	rewritten state.RewriteFieldResult
	staged    config.Pending
}

// startProfileReload 在原请求结束后独立重载配置，沿用其日志归属并记录重载错误。
func startProfileReload(ctx context.Context, pluginID string, reload func(context.Context) error) {
	go func() {
		ctx := context.WithoutCancel(ctx)
		ctx, leave := logscope.Enter(ctx)
		defer leave()
		if err := reload(ctx); err != nil {
			slog.Error(fmt.Sprintf("Failed to reload profile configuration for component %s: %v", pluginID, err), "plugin_id", pluginID, "error", err)
		}
	}()
}

// publishRewrittenBase 发布改写后的基础配置候选，并在请求凭证结束后安排重载与草稿恢复。
func (s *Editor) publishRewrittenBase(ctx context.Context, pluginID, grant string, rewritten state.RewriteFieldResult) (bool, error) {
	staged, err := s.Config.Configurations().Replace(ctx, pluginID, rewritten.BaseGeneration, []byte(rewritten.BaseConfig))
	if err != nil {
		return false, fmt.Errorf("publish rewritten base config: %w", err)
	}
	if value, found := s.profileReplacements.Load(pluginID); found {
		*value.(*profileReplacement) = profileReplacement{grant: grant, rewritten: rewritten, staged: staged}
		return true, nil
	}
	s.profileReplacements.Store(pluginID, &profileReplacement{grant: grant, rewritten: rewritten, staged: staged})
	s.AdminGrants.AfterFinished(grant, func() {
		startProfileReload(ctx, pluginID, func(ctx context.Context) error {
			return s.finishProfileReplacement(ctx, pluginID)
		})
	})
	return true, nil
}

// finishProfileReplacement 重载已发布的候选，并恢复请求期间保留的最新草稿。
func (s *Editor) finishProfileReplacement(ctx context.Context, pluginID string) error {
	// 1. 与管理写入共用包锁，覆盖候选重载与草稿恢复。
	unlock := s.Locks.Lock(pluginID)
	defer unlock()
	value, _ := s.profileReplacements.Load(pluginID)
	defer s.profileReplacements.Delete(pluginID)
	replacement := value.(*profileReplacement)
	rewritten := replacement.rewritten
	// 等待请求结束期间可能有其他管理编辑；保留最新草稿或删除结果，再重载本次候选。
	pendingDraft, err := s.profileReplacementDraft(ctx, pluginID, replacement)
	if err != nil {
		return err
	}
	rewritten.Pending = pendingDraft

	if _, err := s.Config.Configurations().Replace(ctx, pluginID, rewritten.BaseGeneration, []byte(rewritten.BaseConfig)); err != nil {
		return err
	}
	reloadErr := s.Config.ReloadLocked(ctx, pluginID, false)

	// 2. 重载后恢复原草稿的其他编辑，并对齐当前代次和修订。
	if rewritten.Pending == nil {
		return reloadErr
	}
	pending := *rewritten.Pending
	active, err := s.Store.Component.Active(ctx, pluginID)
	if err != nil {
		return errors.Join(reloadErr, err)
	}
	current, err := s.Store.Component.CurrentConfig(ctx, pluginID)
	if err != nil {
		return errors.Join(reloadErr, err)
	}
	pending.BaseGeneration, pending.BaseRevision = active, current.Revision
	return errors.Join(reloadErr, s.Store.Component.PutPendingConfigRevision(ctx, pending))
}

// profileReplacementDraft 保留待重载期间管理端对草稿的最新保存或删除。
func (s *Editor) profileReplacementDraft(ctx context.Context, pluginID string, replacement *profileReplacement) (*component.PendingConfig, error) {
	current, err := s.Store.Component.GetPendingConfig(ctx, pluginID)
	if errors.Is(err, database.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	staged := replacement.staged
	if current.ConfigJSON != string(staged.ConfigJSON) || !current.UpdatedAt.Equal(staged.UpdatedAt) || current.BaseGeneration != staged.BaseGeneration || current.BaseRevision != staged.BaseRevision {
		return &current, nil
	}
	return replacement.rewritten.Pending, nil
}
