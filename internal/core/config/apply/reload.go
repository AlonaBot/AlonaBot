package apply

import (
	"context"
	"path/filepath"

	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	"github.com/AlonaBot/AlonaBot/internal/core/config"
	"github.com/AlonaBot/AlonaBot/internal/core/packages"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
)

// Reload 校验安装与运行状态，再交给候选编排器；显式维护许可允许已停用的 external 组件。
func (s *Editor) Reload(ctx context.Context, id string, manualMigrationApproved bool) (err error) {
	defer problem.Finish(&err)
	unlock := s.Locks.Lock(id)
	defer unlock()
	return s.ReloadLocked(ctx, id, manualMigrationApproved)
}

// ReloadLocked 与管理写操作共用包锁，覆盖读取 Pending、重载和恢复草稿。
func (s *Editor) ReloadLocked(ctx context.Context, id string, manualMigrationApproved bool) error {
	if s.CodeConfig(id) != nil {
		return ErrCodeComponentConfig
	}
	doneWork, err := s.Gate.TryBeginWork()
	if err != nil {
		return err
	}
	defer doneWork()

	in, err := s.Catalog.Installed(ctx, id)
	if err != nil {
		return err
	}
	if in.Role == manifest.RoleWebUI && in.Entrypoint == "" {
		return problem.Precondition("webui has no process to reload")
	}
	if !manualMigrationApproved && s.Projection.State(id) != "Activated" {
		return problem.Precondition("reload requires an activated component")
	}
	if err := s.ReconcileBeforeWrite(ctx, id); err != nil {
		return err
	}
	if in.Source == component.DevelopmentSource {
		if manualMigrationApproved {
			return problem.Precondition("manual migration requires an installed external candidate")
		}
		pending, found, err := s.Configurations().Pending(ctx, id)
		if err != nil {
			return err
		}
		if found {
			// 开发组件从编辑文件启动；保留 Pending 直到重启成功，失败仍可修订后重载。
			name := filepath.Join(filepath.Dir(s.PackageDir), "plugins", id, config.SnapshotFile)
			if err := ReplaceDevelopmentConfig(name, pending.ConfigJSON); err != nil {
				return err
			}
			if err := s.Changes.Reload(ctx, id, manualMigrationApproved, nil); err != nil {
				return err
			}
			return s.Configurations().Discard(ctx, id)
		}
	}
	var snapshotInput []byte
	if in.Source != component.DevelopmentSource {
		m, err := s.Catalog.Manifest(ctx, id)
		if err != nil {
			return err
		}
		if err := packages.CheckWebUIVersion(m); err != nil {
			return err
		}
		if err := packages.CheckProtocol(m); err != nil {
			return err
		}

		if _, found, err := s.Configurations().Pending(ctx, id); err != nil {
			return err
		} else if !found {
			snapshotInput, err = s.Configurations().Snapshot(ctx, id)
			if err != nil {
				return err
			}
			if _, err := s.WriteConfigLocked(ctx, id, nil, snapshotInput, false, nil); err != nil {
				return err
			}
		}
	}
	return s.Changes.Reload(ctx, id, manualMigrationApproved, snapshotInput)
}
