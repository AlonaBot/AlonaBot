package apply

import (
	"context"
	"crypto/rand"

	"github.com/AlonaBot/AlonaBot/internal/core/config"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
)

// PatchOwn 仅基于调用方当前代次的 Active 应用补丁，保留已有草稿。
func (s *Editor) PatchOwn(ctx context.Context, caller router.Caller, baseRevision uint64, raw []byte) (Result, error) {
	patch, err := validateOwnPatch(raw)
	if err != nil {
		return Result{}, err
	}

	// 1. 与管理入口串行，直接基于 Active 准备候选，保留用户已有的 Pending。
	unlock, acquired := s.Locks.TryLock(caller.PluginID)
	if !acquired {
		return Result{}, problem.Precondition("plugin management is in progress")
	}
	defer unlock()
	return s.patchOwnLocked(ctx, caller, baseRevision, patch)
}

// PatchOwnLocked 在调用方已持有对应组件管理锁的前提下应用默认配置补丁。
func (s *Editor) PatchOwnLocked(ctx context.Context, caller router.Caller, baseRevision uint64, raw []byte) (Result, error) {
	patch, err := validateOwnPatch(raw)
	if err != nil {
		return Result{}, err
	}
	return s.patchOwnLocked(ctx, caller, baseRevision, patch)
}

// validateOwnPatch 规范化补丁 JSON 并拒绝包含秘密占位符的写入。
func validateOwnPatch(raw []byte) ([]byte, error) {
	patch, err := config.Canonical(raw)
	if err != nil {
		return nil, err
	}
	var fields map[string]any
	if err := DecodeConfigObject(patch, &fields); err != nil {
		return nil, err
	}
	if err := RejectSecretMarkers(fields); err != nil {
		return nil, err
	}
	return patch, nil
}

// patchOwnLocked 在组件锁内执行补丁应用并返回本次操作的公开结果。
func (s *Editor) patchOwnLocked(ctx context.Context, caller router.Caller, baseRevision uint64, patch []byte) (Result, error) {
	// 1. 直接基于 Active 准备候选，保留用户已有的 Pending。
	operation, err := s.applyConfigLocked(ctx, caller.PluginID, Request{OperationID: "config-" + rand.Text(), BaseGeneration: caller.GenerationID, BaseRevision: baseRevision, source: &caller, patch: patch})
	if err != nil {
		return Result{}, err
	}

	// 2. 只返回本次操作的公开结果。文件同步失败时仍返回已提交的修订。
	result, err := s.ReadResult(ctx, operation)
	if err != nil {
		return Result{}, err
	}
	return result, nil
}
