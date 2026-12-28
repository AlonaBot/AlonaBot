package manage

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/config"
	"github.com/AlonaBot/AlonaBot/internal/core/packages"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
)

// Candidates 接收通过管理前置校验的候选操作，由候选编排器实现。
type Candidates interface {
	Reload(ctx context.Context, id string, manualMigrationApproved bool, snapshotInput []byte) error
	Update(ctx context.Context, id string, staged *packages.Staged, manualMigrationApproved bool) error
	Rollback(ctx context.Context, id, generation string, manualMigrationApproved bool) error
}

// unsupported 构造候选编排未装配时的安全错误。
func unsupported() error {
	return &validate.Error{Code: pb.ErrorCode_ERROR_CODE_UNSUPPORTED, Message: "candidate orchestration is not available"}
}

// Reload 校验安装与运行状态，再交给候选编排器；显式维护许可允许已停用的 external 组件。
func (s *Service) Reload(ctx context.Context, id string, manualMigrationApproved bool) (err error) {
	defer finish(&err)
	unlock := s.lock(id)
	defer unlock()
	return s.reloadLocked(ctx, id, manualMigrationApproved)
}

// reloadLocked 与管理写操作共用包锁，覆盖读取 Pending、重载和恢复草稿。
func (s *Service) reloadLocked(ctx context.Context, id string, manualMigrationApproved bool) error {
	if s.opt.Components.CodeConfig(id) != nil {
		return errCodeComponentConfig
	}
	doneWork, err := s.lifecycle.tryBeginWork()
	if err != nil {
		return err
	}
	defer doneWork()

	in, err := s.installed(ctx, id)
	if err != nil {
		return err
	}
	if in.Role == manifest.RoleWebUI && in.Entrypoint == "" {
		return precondition("webui has no process to reload")
	}
	if !manualMigrationApproved && s.opt.Components.State(id) != "Activated" {
		return precondition("reload requires an activated component")
	}
	if err := s.reconcileBeforeConfigWrite(ctx, id); err != nil {
		return err
	}
	if in.Source == component.DevelopmentSource {
		if manualMigrationApproved {
			return precondition("manual migration requires an installed external candidate")
		}
		pending, found, err := s.configurations().Pending(ctx, id)
		if err != nil {
			return err
		}
		if found {
			// 开发组件从编辑文件启动；保留 Pending 直到重启成功，失败仍可修订后重载。
			name := filepath.Join(filepath.Dir(s.opt.Packages), "plugins", id, config.SnapshotFile)
			if err := replaceDevelopmentConfig(name, pending.ConfigJSON); err != nil {
				return err
			}
			if err := s.opt.Components.Reload(ctx, id, manualMigrationApproved, nil); err != nil {
				return err
			}
			return s.configurations().Discard(ctx, id)
		}
	}
	var snapshotInput []byte
	if in.Source != component.DevelopmentSource {
		m, err := s.manifest(ctx, id)
		if err != nil {
			return err
		}
		if err := packages.CheckWebUIVersion(m); err != nil {
			return err
		}
		if err := packages.CheckProtocol(m); err != nil {
			return err
		}

		if _, found, err := s.configurations().Pending(ctx, id); err != nil {
			return err
		} else if !found {
			snapshotInput, err = s.configurations().Snapshot(ctx, id)
			if err != nil {
				return err
			}
			if _, err := s.writeConfigLocked(ctx, id, nil, snapshotInput, false, nil); err != nil {
				return err
			}
		}
	}
	return s.opt.Components.Reload(ctx, id, manualMigrationApproved, snapshotInput)
}

// UpdateResult 返回本次更新的清单警告。
type UpdateResult struct {
	Warnings []string `json:"warnings,omitempty"`
}

// Update 更新已安装组件，并返回候选安装包的预检警告。
// 固定服务发起的更新只接受更高版本，已是最新版本时返回 errUpToDate。
func (s *Service) Update(ctx context.Context, id string, req InstallRequest, manualMigrationApproved bool) (result UpdateResult, err error) {
	defer finish(&err)
	doneWork, err := s.lifecycle.tryBeginWork()
	if err != nil {
		return result, err
	}
	defer doneWork()

	// 1. 在目录锁外完成可选的源码构建。请求未指定来源时，使用已安装组件绑定的 GitHub 仓库。
	if req.Build {
		if req.Source == "" {
			in, err := s.installed(ctx, id)
			if err != nil {
				return result, err
			}
			req.Source = strings.TrimPrefix(in.Source, "github.com/")
		}
		if req.built, err = s.buildSource(ctx, req, req.buildLog()); err != nil {
			return result, err
		}
		defer func() { err = errors.Join(err, req.built.remove()) }()
	}

	// 2. 持目录锁和组件锁确定更新来源并预检归档；源码构建的安装包仍须核对来源绑定。
	if !req.lock(&s.catalog) {
		return result, precondition("component management is in progress")
	}
	defer s.catalog.Unlock()
	mutex := s.packageLock(id)
	if !req.lock(mutex) {
		return result, precondition("component management is in progress: " + id)
	}
	defer mutex.Unlock()
	in, err := s.installed(ctx, id)
	if err != nil {
		return result, err
	}
	if in.Source == component.DevelopmentSource {
		return result, developmentError(id)
	}
	if req.Source == "" && req.Archive == "" {
		bundled, version, err := s.bundledUpdate(ctx, id)
		if err != nil {
			return result, err
		}
		if version != "" {
			bundled.Confirm, bundled.Replace = req.Confirm, req.Replace
			req = bundled
		} else {
			req.Source = strings.TrimPrefix(in.Source, "github.com/")
			if req.invocation {
				req.newerThan = in.Version
			}
		}
	}
	staged, err := s.prepare(ctx, req)
	if err != nil {
		return result, err
	}
	defer func() { err = errors.Join(err, staged.Discard()) }()
	result.Warnings = staged.Warnings

	// 3. 核对候选身份、来源、入口点和 pin，并检查依赖与降版影响；有受影响组件时先取得确认。
	m := staged.Manifest
	if m.ID != id || m.Role != in.Role || m.AdapterID != in.AdapterID {
		return result, invalid("candidate identity differs from installed component")
	}
	if m.Source != in.Source {
		return result, denied("candidate source differs from installed binding")
	}
	if in.Role == component.RoleWebUI && in.Entrypoint != "" && m.Entrypoint == "" {
		return result, precondition("updating a WebUI with an entrypoint to a static WebUI is not supported")
	}
	if in.Pin != "" && m.Version != in.Pin {
		return result, precondition("candidate version does not match pin: " + in.Pin)
	}
	affected, err := s.affected(ctx, in, m.Version)
	if err != nil {
		return result, err
	}
	if len(affected) != 0 && !req.Confirm {
		return result, &ErrNeedsConfirm{Affected: affected}
	}
	if err := s.checkCycles(ctx, m, nil); err != nil {
		return result, err
	}
	if err := s.dependencies(ctx, m); err != nil {
		return result, err
	}

	// 4. 根据 Active 和 WebUI 入口点选择直接替换或候选切换。直接替换也须先核对迁移限制。
	active, err := s.opt.Store.Component.Active(ctx, id)
	if err != nil {
		return result, err
	}
	firstWebUIProcess := in.Role == component.RoleWebUI && in.Entrypoint == "" && m.Entrypoint != ""
	if in.Role == component.RoleWebUI && in.Entrypoint == "" && m.Entrypoint == "" || active == "" && !firstWebUIProcess {
		// 直接替换包时不会进入 Journal，仍须遵守更新的维护门槛。
		if manualMigrationApproved {
			return result, precondition("manual migration requires an active process generation")
		}
		previous, err := s.manifest(ctx, id)
		if err != nil {
			return result, err
		}
		if previous.PrepareEffects == manifest.EffectsExternal || m.PrepareEffects == manifest.EffectsExternal {
			return result, &validate.Error{Code: pb.ErrorCode_ERROR_CODE_NEEDS_MANUAL_MIGRATION, Message: "direct package replacement requires manual migration of external data"}
		}

		if _, err := staged.MoveTo(s.opt.Packages); err != nil {
			return result, err
		}
		return result, s.opt.Store.Component.ReplaceProgram(ctx, id, m.Version, m.Entrypoint, "", staged.Digest)
	}
	return result, s.opt.Components.Update(ctx, id, staged, manualMigrationApproved)
}

// Rollback 将组件切回指定保留代次，丢弃该代次之后的本地写入须经确认。
func (s *Service) Rollback(ctx context.Context, id, generation string, confirm, manualMigrationApproved bool) (err error) {
	defer finish(&err)
	doneWork, err := s.lifecycle.tryBeginWork()
	if err != nil {
		return err
	}
	defer doneWork()

	// 1. 在目录锁和组件锁内读取目标代次的安装包声明，排除开发组件及不属于该组件的代次。
	s.catalog.Lock()
	defer s.catalog.Unlock()
	unlock := s.lock(id)
	defer unlock()
	in, err := s.installed(ctx, id)
	if err != nil {
		return err
	}
	if in.Source == component.DevelopmentSource {
		return developmentError(id)
	}
	if generation == "" {
		return invalid("generation is required")
	}
	configs, err := s.opt.Store.Component.PluginGenerationConfigs(ctx, id)
	if err != nil {
		return err
	}
	if _, ok := configs[generation]; !ok {
		return &validate.Error{Code: pb.ErrorCode_ERROR_CODE_NOT_FOUND, Message: "generation does not belong to component"}
	}
	m, err := s.rollbackManifest(ctx, in, generation)
	if err != nil {
		return err
	}

	// 2. 将回退、写入丢弃及依赖影响交给调用方确认。
	affected, err := s.affected(ctx, in, m.Version)
	if err != nil {
		return err
	}
	if !confirm {
		return &ErrNeedsConfirm{Affected: append([]string{"rollback to generation: " + generation, "discard local writes after generation: " + generation}, affected...)}
	}

	// 3. 确认后验证目标声明的依赖，再将指定代次交给候选编排器。
	if err := s.checkCycles(ctx, m, nil); err != nil {
		return err
	}
	if err := s.dependencies(ctx, m); err != nil {
		return err
	}
	return s.opt.Components.Rollback(ctx, id, generation, manualMigrationApproved)
}

// rollbackManifest 校验回退代次仍受保留，再读取该代次程序包的声明。
func (s *Service) rollbackManifest(ctx context.Context, in component.Install, generation string) (*manifest.Manifest, error) {
	// 1. 核对目标代次仍在保留列表内，且与当前 Active 不同。
	retained, err := s.opt.Store.Component.Retained(ctx, in.PluginID)
	if err != nil {
		return nil, err
	}
	active, err := s.opt.Store.Component.Active(ctx, in.PluginID)
	if err != nil {
		return nil, err
	}
	if generation == active || !slices.Contains(retained, generation) {
		return nil, precondition("rollback requires a retained generation other than active")
	}

	// 2. 用目标代次已提交的版本和构建摘要定位安装包，再读取声明。
	records, err := s.opt.Store.Component.Journals(ctx, in.PluginID)
	if err != nil {
		return nil, err
	}
	for _, record := range records {
		if record.Phase != component.JournalCommitted || record.NewGeneration != generation {
			continue
		}

		in.Version, in.BuildDigest = record.Version, record.BuildDigest
		raw, err := os.ReadFile(filepath.Join(s.directory(in), "plugin.yaml"))
		if err != nil {
			return nil, err
		}
		parsed, err := manifest.Parse(raw)
		if err != nil {
			return nil, err
		}
		if err := packages.CheckWebUIVersion(parsed.Manifest); err != nil {
			return nil, err
		}
		if err := packages.CheckProtocol(parsed.Manifest); err != nil {
			return nil, err
		}
		return parsed.Manifest, nil
	}

	return nil, precondition("retained generation has no committed program snapshot")
}
