package config

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/core/state/database"
)

// Pending 保存一份待激活的配置编辑，只在它所基于的代次仍是插件当前 Active 时有效。
type Pending struct {
	PluginID       string
	BaseGeneration string // 编辑所基于的代次；尚无 Active 时为空串
	BaseRevision   uint64
	ConfigJSON     []byte // 完整的规范 JSON 对象
	UpdatedAt      time.Time
}

// Service 读写插件的 Pending 配置；Active 代次的切换由组件状态库负责。
type Service struct {
	store   *component.Store
	dataDir string
}

// New 返回使用 store 与 dataDir 下编辑快照的配置服务。
func New(store *component.Store, dataDir string) *Service {
	return &Service{store: store, dataDir: dataDir}
}

// Pending 返回插件的有效 Pending；base 已不等于当前 Active 时视为不存在。
func (s *Service) Pending(ctx context.Context, pluginID string) (Pending, bool, error) {
	unlock := s.store.LockPlugin(pluginID)
	defer unlock()
	active, err := s.active(ctx, pluginID)
	if err != nil {
		return Pending{}, false, err
	}
	return s.pending(ctx, pluginID, active)
}

// Replace 用 full 完整替换 Pending；baseGeneration 不是当前 Active 时拒绝陈旧提交。
func (s *Service) Replace(ctx context.Context, pluginID, baseGeneration string, full []byte) (Pending, error) {
	unlock := s.store.LockPlugin(pluginID)
	defer unlock()

	// 1. 先拒绝陈旧提交，避免调用方拿旧代次覆盖别人的编辑。
	if err := s.checkBase(ctx, pluginID, baseGeneration); err != nil {
		return Pending{}, err
	}

	// 2. 完整替换使用调用方给出的对象，规范化后写入。
	configJSON, err := Canonical(full)
	if err != nil {
		return Pending{}, err
	}
	return s.put(ctx, pluginID, baseGeneration, configJSON)
}

// ReplaceRevision 原子拒绝陈旧代次或配置修订上的编辑，原 Replace 保留代次检查入口。
func (s *Service) ReplaceRevision(ctx context.Context, pluginID, baseGeneration string, baseRevision uint64, full []byte) (Pending, error) {
	unlock := s.store.LockPlugin(pluginID)
	defer unlock()
	canonical, err := Canonical(full)
	if err != nil {
		return Pending{}, err
	}
	pending := Pending{PluginID: pluginID, BaseGeneration: baseGeneration, BaseRevision: baseRevision, ConfigJSON: canonical, UpdatedAt: time.UnixMilli(time.Now().UnixMilli())}
	err = s.store.PutPendingConfigRevision(ctx, component.PendingConfig{PluginID: pluginID, BaseGeneration: baseGeneration, BaseRevision: baseRevision, ConfigJSON: string(canonical), UpdatedAt: pending.UpdatedAt})
	if errors.Is(err, component.ErrStaleConfigRevision) {
		return Pending{}, configError(pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, "base revision is not the current active configuration")
	}
	return pending, err
}

// Patch 按 RFC 7396 把 patch 合并到有效 Pending，没有 Pending 时合并到 Active 的配置；
// 插件尚无 Active 时以空对象为基础。
func (s *Service) Patch(ctx context.Context, pluginID, baseGeneration string, patch []byte) (Pending, error) {
	unlock := s.store.LockPlugin(pluginID)
	defer unlock()

	// 1. 先拒绝陈旧提交。
	if err := s.checkBase(ctx, pluginID, baseGeneration); err != nil {
		return Pending{}, err
	}

	// 2. 取基础文档，再按 RFC 7396 合并。
	base, err := s.patchBase(ctx, pluginID, baseGeneration)
	if err != nil {
		return Pending{}, err
	}
	configJSON, err := MergePatch(base, patch)
	if err != nil {
		return Pending{}, err
	}
	return s.put(ctx, pluginID, baseGeneration, configJSON)
}

// ImportSnapshot 把 <dataDir>/plugins/<id>/config.json 导入为以当前 Active 为基础的 Pending；
// 不改变 Active。文件缺失且已有 Active 时补建快照；尚无 Active 时返回 NOT_FOUND。
// 内容不是 JSON 对象返回 INVALID_ARGUMENT 且不改已有 Pending。
func (s *Service) ImportSnapshot(ctx context.Context, pluginID string) (Pending, error) {
	unlock := s.store.LockPlugin(pluginID)
	defer unlock()

	// 1. 导入以当前 Active 为基础，因此先确认插件存在并读出代次。
	active, err := s.active(ctx, pluginID)
	if err != nil {
		return Pending{}, err
	}
	raw, err := s.snapshot(ctx, pluginID, active)
	if err != nil {
		return Pending{}, err
	}
	configJSON, err := Canonical(raw)
	if err != nil {
		return Pending{}, err
	}
	return s.put(ctx, pluginID, active, configJSON)
}

// Snapshot 读取编辑快照，已有 Active 且文件缺失时从状态库补建。
func (s *Service) Snapshot(ctx context.Context, pluginID string) ([]byte, error) {
	unlock := s.store.LockPlugin(pluginID)
	defer unlock()
	active, err := s.active(ctx, pluginID)
	if err != nil {
		return nil, err
	}
	return s.snapshot(ctx, pluginID, active)
}

// snapshot 读取插件配置快照。文件缺失且已有 Active 时，从状态库重建。
func (s *Service) snapshot(ctx context.Context, pluginID, active string) ([]byte, error) {
	// 快照只从状态库补建；已有编辑的对象检查由导入入口执行。
	path := filepath.Join(s.dataDir, "plugins", pluginID, SnapshotFile)
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) && active != "" {
		stored, readErr := s.store.EffectiveGenerationConfig(ctx, active)
		if readErr != nil {
			return nil, readErr
		}
		if err := writeSnapshot(path, []byte(stored), nil, true); err != nil {
			return nil, err
		}
		raw, err = os.ReadFile(path)
	}
	if errors.Is(err, os.ErrNotExist) {
		return nil, configError(pb.ErrorCode_ERROR_CODE_NOT_FOUND, "config snapshot %s does not exist", path)
	} else if err != nil {
		return nil, configError(pb.ErrorCode_ERROR_CODE_INTERNAL, "read config snapshot %s: %v", path, err)
	}
	return raw, nil
}

// Discard 删除插件的 Pending；没有 Pending 时什么也不做。
func (s *Service) Discard(ctx context.Context, pluginID string) error {
	unlock := s.store.LockPlugin(pluginID)
	defer unlock()
	if err := s.store.DeletePendingConfig(ctx, pluginID); err != nil {
		return configError(pb.ErrorCode_ERROR_CODE_INTERNAL, "delete pending config for plugin %s: %v", pluginID, err)
	}
	return nil
}

// active 返回插件当前 Active 代次，未激活时为空串。
func (s *Service) active(ctx context.Context, pluginID string) (string, error) {
	generation, err := s.store.Active(ctx, pluginID)
	if errors.Is(err, database.ErrNotFound) {
		return "", configError(pb.ErrorCode_ERROR_CODE_NOT_FOUND, "plugin %s: %v", pluginID, err)
	} else if err != nil {
		return "", configError(pb.ErrorCode_ERROR_CODE_INTERNAL, "read active generation of plugin %s: %v", pluginID, err)
	}
	return generation, nil
}

// checkBase 要求 baseGeneration 等于当前 Active，否则说明调用方基于旧代次。
func (s *Service) checkBase(ctx context.Context, pluginID, baseGeneration string) error {
	active, err := s.active(ctx, pluginID)
	if err != nil {
		return err
	}
	if baseGeneration != active {
		return configError(pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION,
			"base generation %q is not the current active generation %q of plugin %s", baseGeneration, active, pluginID)
	}
	return nil
}

// pending 读取 Pending，并按 active 判断它是否仍然有效。
func (s *Service) pending(ctx context.Context, pluginID, active string) (Pending, bool, error) {
	stored, err := s.store.GetPendingConfig(ctx, pluginID)
	if errors.Is(err, database.ErrNotFound) {
		return Pending{}, false, nil
	} else if err != nil {
		return Pending{}, false, configError(pb.ErrorCode_ERROR_CODE_INTERNAL, "read pending config for plugin %s: %v", pluginID, err)
	}
	if stored.BaseGeneration != active {
		return Pending{}, false, nil
	}
	current, err := s.store.CurrentConfig(ctx, pluginID)
	if err != nil {
		return Pending{}, false, err
	}
	if stored.BaseRevision != current.Revision {
		return Pending{}, false, nil
	}
	return Pending{
		PluginID:       stored.PluginID,
		BaseGeneration: stored.BaseGeneration,
		BaseRevision:   stored.BaseRevision,
		ConfigJSON:     []byte(stored.ConfigJSON),
		UpdatedAt:      stored.UpdatedAt,
	}, true, nil
}

// patchBase 给出 Patch 的基础文档：有效 Pending，否则当前 Active 的配置，否则空对象。
func (s *Service) patchBase(ctx context.Context, pluginID, active string) ([]byte, error) {
	if pending, found, err := s.pending(ctx, pluginID, active); err != nil {
		return nil, err
	} else if found {
		return pending.ConfigJSON, nil
	}
	if active == "" {
		return []byte("{}"), nil
	}
	snapshot, err := s.store.EffectiveGenerationConfig(ctx, active)
	if err != nil {
		return nil, configError(pb.ErrorCode_ERROR_CODE_INTERNAL, "read config of generation %s: %v", active, err)
	}
	return []byte(snapshot), nil
}

// put 写入 Pending，updated_at 取当前时间。
func (s *Service) put(ctx context.Context, pluginID, baseGeneration string, configJSON []byte) (Pending, error) {
	current, err := s.store.CurrentConfig(ctx, pluginID)
	if err != nil {
		return Pending{}, err
	}
	updatedAt := time.UnixMilli(time.Now().UnixMilli()) // 与状态库的毫秒精度保持一致
	stored := component.PendingConfig{
		PluginID:       pluginID,
		BaseGeneration: baseGeneration,
		BaseRevision:   current.Revision,
		ConfigJSON:     string(configJSON),
		UpdatedAt:      updatedAt,
	}
	if err := s.store.PutPendingConfig(ctx, stored); err != nil {
		return Pending{}, configError(pb.ErrorCode_ERROR_CODE_INTERNAL, "write pending config for plugin %s: %v", pluginID, err)
	}
	return Pending{
		PluginID:       pluginID,
		BaseGeneration: baseGeneration,
		BaseRevision:   current.Revision,
		ConfigJSON:     configJSON,
		UpdatedAt:      updatedAt,
	}, nil
}
