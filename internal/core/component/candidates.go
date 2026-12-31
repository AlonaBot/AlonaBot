package component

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
	"github.com/AlonaBot/AlonaBot/internal/core/packages"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
)

// UpdateResult 返回本次更新的清单警告。
type UpdateResult struct {
	Warnings []string `json:"warnings,omitempty"`
}

// Update 更新已安装组件，并返回候选安装包的预检警告。
// 固定服务发起的更新只接受更高版本，已是最新版本时返回 errUpToDate。
func (s *Installer) Update(ctx context.Context, id string, req Installation, manualMigrationApproved bool) (result UpdateResult, err error) {
	defer problem.Finish(&err)
	doneWork, err := s.Gate.TryBeginWork()
	if err != nil {
		return result, err
	}
	defer doneWork()

	// 1. 在目录锁外完成可选的源码构建。请求未指定来源时，使用已安装组件绑定的 GitHub 仓库。
	if req.Build {
		if req.Source == "" {
			in, err := s.Catalog.Installed(ctx, id)
			if err != nil {
				return result, err
			}
			req.Source = strings.TrimPrefix(in.Source, "github.com/")
		}
		if req.built, err = s.Builder.Build(ctx, req.InstallRequest, req.Preview, req.buildLog()); err != nil {
			return result, err
		}
		defer func() { err = errors.Join(err, req.built.Remove()) }()
	}

	// 2. 持目录锁和组件锁确定更新来源并预检归档；源码构建的安装包仍须核对来源绑定。
	if !req.lock(s.CatalogLock) {
		return result, problem.Precondition("component management is in progress")
	}
	defer s.CatalogLock.Unlock()
	unlock, acquired := s.lockPackage(id, req.FromPlugin)
	if !acquired {
		return result, problem.Precondition("component management is in progress: " + id)
	}
	defer unlock()
	in, err := s.Catalog.Installed(ctx, id)
	if err != nil {
		return result, err
	}
	if in.Source == component.DevelopmentSource {
		return result, developmentError(id)
	}
	if req.Source == "" && req.Archive == "" {
		bundled, version, err := s.Inventory.bundledUpdate(ctx, id)
		if err != nil {
			return result, err
		}
		if version != "" {
			bundled.Confirm, bundled.Replace = req.Confirm, req.Replace
			req.InstallRequest = bundled
		} else {
			req.Source = strings.TrimPrefix(in.Source, "github.com/")
			if req.FromPlugin {
				req.newerThan = in.Version
			}
		}
	}
	staged, err := s.Archives.prepare(ctx, req)
	if err != nil {
		return result, err
	}
	defer func() { err = errors.Join(err, staged.Discard()) }()
	result.Warnings = staged.Warnings

	affected, err := s.updateImpact(ctx, in, staged.Manifest)
	if err != nil {
		return result, err
	}
	if len(affected) != 0 && !req.Confirm {
		return result, &problem.ErrNeedsConfirm{Affected: affected}
	}
	return result, s.applyUpdate(ctx, in, staged, manualMigrationApproved)
}

// updateImpact 在目录锁和组件锁内核对来源、身份和版本约束，列出更新影响。
func (s *Installer) updateImpact(ctx context.Context, in component.Install, m *manifest.Manifest) ([]string, error) {
	if m.ID != in.PluginID || m.Role != in.Role || m.AdapterID != in.AdapterID {
		return nil, problem.Invalid("candidate identity differs from installed component")
	}
	if m.Source != in.Source {
		return nil, problem.Denied("candidate source differs from installed binding")
	}
	if in.Role == component.RoleWebUI && in.Entrypoint != "" && m.Entrypoint == "" {
		return nil, problem.Precondition("updating a WebUI with an entrypoint to a static WebUI is not supported")
	}
	if in.Pin != "" && m.Version != in.Pin {
		return nil, problem.Precondition("candidate version does not match pin: " + in.Pin)
	}
	return s.Catalog.Affected(ctx, in, m.Version)
}

// applyUpdate 在调用方持锁并确认影响后提交已预检的候选包。
func (s *Installer) applyUpdate(ctx context.Context, in component.Install, staged *packages.Staged, manualMigrationApproved bool) error {
	// 1. 提交前核对依赖关系。
	id, m := in.PluginID, staged.Manifest
	if err := s.Catalog.CheckCycles(ctx, m, nil); err != nil {
		return err
	}
	if err := s.Catalog.RequireDependencies(ctx, m); err != nil {
		return err
	}

	// 2. 根据 Active 和 WebUI 入口点选择直接替换或候选切换。直接替换也须先核对迁移限制。
	active, err := s.Store.Active(ctx, id)
	if err != nil {
		return err
	}
	firstWebUIProcess := in.Role == component.RoleWebUI && in.Entrypoint == "" && m.Entrypoint != ""
	if in.Role == component.RoleWebUI && in.Entrypoint == "" && m.Entrypoint == "" || active == "" && !firstWebUIProcess {
		// 直接替换包时不会进入 Journal，仍须遵守更新的维护门槛。
		if manualMigrationApproved {
			return problem.Precondition("manual migration requires an active process generation")
		}
		previous, err := s.Catalog.Manifest(ctx, id)
		if err != nil {
			return err
		}
		if previous.PrepareEffects == manifest.EffectsExternal || m.PrepareEffects == manifest.EffectsExternal {
			return &validate.Error{Code: pb.ErrorCode_ERROR_CODE_NEEDS_MANUAL_MIGRATION, Message: "direct package replacement requires manual migration of external data"}
		}

		if _, _, err := staged.PublishUpdate(s.Catalog.PackageDir); err != nil {
			return err
		}
		return s.Store.ReplaceProgram(ctx, id, m.Version, m.Entrypoint, "", staged.Digest)
	}
	return s.Changes.Update(ctx, id, staged, manualMigrationApproved)
}

// Rollback 将组件切回指定保留代次，丢弃该代次之后的本地写入须经确认。
func (s *Installer) Rollback(ctx context.Context, id, generation string, confirm, manualMigrationApproved bool) (err error) {
	defer problem.Finish(&err)
	doneWork, err := s.Gate.TryBeginWork()
	if err != nil {
		return err
	}
	defer doneWork()

	// 1. 在目录锁和组件锁内读取目标代次的安装包声明，排除开发组件及不属于该组件的代次。
	s.CatalogLock.Lock()
	defer s.CatalogLock.Unlock()
	unlock := s.Locks.Lock(id)
	defer unlock()
	in, err := s.Catalog.Installed(ctx, id)
	if err != nil {
		return err
	}
	if in.Source == component.DevelopmentSource {
		return developmentError(id)
	}
	if generation == "" {
		return problem.Invalid("generation is required")
	}
	configs, err := s.Store.PluginGenerationConfigs(ctx, id)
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
	affected, err := s.Catalog.Affected(ctx, in, m.Version)
	if err != nil {
		return err
	}
	if !confirm {
		return &problem.ErrNeedsConfirm{Affected: append([]string{"rollback to generation: " + generation, "discard local writes after generation: " + generation}, affected...)}
	}

	// 3. 确认后验证目标声明的依赖，再将指定代次交给候选编排器。
	if err := s.Catalog.CheckCycles(ctx, m, nil); err != nil {
		return err
	}
	if err := s.Catalog.RequireDependencies(ctx, m); err != nil {
		return err
	}
	return s.Changes.Rollback(ctx, id, generation, manualMigrationApproved)
}

// rollbackManifest 校验回退代次仍受保留，再读取该代次程序包的声明。
func (s *Installer) rollbackManifest(ctx context.Context, in component.Install, generation string) (*manifest.Manifest, error) {
	// 1. 核对目标代次仍在保留列表内，且与当前 Active 不同。
	retained, err := s.Store.Retained(ctx, in.PluginID)
	if err != nil {
		return nil, err
	}
	active, err := s.Store.Active(ctx, in.PluginID)
	if err != nil {
		return nil, err
	}
	if generation == active || !slices.Contains(retained, generation) {
		return nil, problem.Precondition("rollback requires a retained generation other than active")
	}

	// 2. 用目标代次已提交的版本和构建摘要定位安装包，再读取声明。
	records, err := s.Store.Journals(ctx, in.PluginID)
	if err != nil {
		return nil, err
	}
	for _, record := range records {
		if record.Phase != component.JournalCommitted || record.NewGeneration != generation {
			continue
		}

		in.Version, in.BuildDigest = record.Version, record.BuildDigest
		raw, err := os.ReadFile(filepath.Join(s.Catalog.Directory(in), "plugin.yaml"))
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

	return nil, problem.Precondition("retained generation has no committed program snapshot")
}
