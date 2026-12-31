package component

import (
	"context"
	"errors"
	"io"
	"os"
	"slices"
	"sync"

	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	"github.com/AlonaBot/AlonaBot/internal/core/build"
	"github.com/AlonaBot/AlonaBot/internal/core/packages"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/core/state/database"
	"github.com/AlonaBot/AlonaBot/internal/core/trust"
)

// Installation 包含经入口授权的执行参数，用户提交的 JSON 仅解析公开请求。
type Installation struct {
	packages.InstallRequest
	Preview    bool            `json:"-"` // 只由安装预览端点设置。
	built      *build.Artifact // Install 与 Update 在取得目录锁之前完成的构建产物。
	Output     io.Writer       `json:"-"` // 源码构建日志；nil 时丢弃。
	FromPlugin bool            `json:"-"` // 固定服务立即尝试管理锁，避免与调用方排空互等。
	newerThan  string          // 仅接受高于此版本的 GitHub 发布；空串不比较。
}

// ErrUpToDate 表示来源的最新发布就是已安装版本。
var ErrUpToDate = problem.Precondition("component is up to date")

// Install 先完成下载与预检，再确认信任及同类替换，最后登记不可变安装包。
func (s *Installer) Install(ctx context.Context, req Installation) (result Package, err error) {
	defer problem.Finish(&err)
	doneWork, err := s.Gate.TryBeginWork()
	if err != nil {
		return result, err
	}
	defer doneWork()

	// 1. 在目录锁外完成可选的源码构建，避免阻塞其他管理操作。
	commit := ""
	if req.Build {
		if req.built, err = s.Builder.Build(ctx, req.InstallRequest, req.Preview, req.buildLog()); err != nil {
			return result, err
		}
		defer func() { err = errors.Join(err, req.built.Remove()) }()
		commit = req.built.Commit
	}

	// 2. 按目录、实例、组件的顺序取得管理锁，并核对包的安装身份。
	if !req.lock(s.CatalogLock) {
		return result, problem.Precondition("component management is in progress")
	}
	defer s.CatalogLock.Unlock()
	var staged *packages.Staged
	sourcePreview := req.Build && req.Preview
	if sourcePreview {
		staged = &packages.Staged{Manifest: req.built.Project}
	} else {
		staged, err = s.Archives.prepare(ctx, req)
		if err != nil {
			return result, err
		}
		defer func() { err = errors.Join(err, staged.Discard()) }()
	}
	m := staged.Manifest
	if req.Expected != nil && !req.Expected.Matches(m, commit) {
		return result, problem.Precondition("package changed; review the installation again")
	}
	if !req.lock(s.InstanceLock) {
		return result, problem.Precondition("adapter instance management is in progress")
	}
	defer s.InstanceLock.Unlock()
	unlock, acquired := s.lockPackage(m.ID, req.FromPlugin)
	if !acquired {
		return result, problem.Precondition("component management is in progress: " + m.ID)
	}
	defer unlock()
	in := component.Install{PluginID: m.ID, Role: m.Role, AdapterID: m.AdapterID, Source: m.Source,
		Version: m.Version, Entrypoint: m.Entrypoint, BuildDigest: staged.Digest}
	if in.Source == component.DevelopmentSource {
		return result, problem.Invalid("dev source is reserved for library components")
	}
	previous, err := s.Store.GetInstall(ctx, m.ID)
	if err == nil {
		if !previous.Uninstalled {
			reviewed := req.Expected != nil && req.Expected.Review != nil
			if m.Role != component.RolePlugin || req.FromPlugin || !req.Preview && !reviewed {
				return result, problem.Exists("component is already installed: " + m.ID)
			}
			return s.installUpdate(ctx, req, previous, staged, commit)
		}
		if previous.Source != in.Source || previous.Role != in.Role || previous.AdapterID != in.AdapterID {
			return result, problem.Denied("reinstallation source or identity differs from retained binding")
		}
		if !sourcePreview && in.Role == component.RoleWebUI && in.Entrypoint == "" {
			active, err := s.Store.Active(ctx, in.PluginID)
			if err != nil {
				return result, err
			}
			if active != "" {
				return result, problem.Precondition("cannot install a static WebUI while a process generation is retained; reinstall the process WebUI or explicitly remove its data with uninstall --purge-data")
			}
		}
	} else if !errors.Is(err, database.ErrNotFound) {
		return result, err
	}

	// 3. 预览替换影响和来源信任要求。确认并通过依赖环检查后才改动已安装组件。
	replaced, confirmation, err := s.planInstallReplacement(ctx, in, req.Replace || req.Preview)
	if err != nil {
		return result, err
	}
	review := packages.InstallReview{Replaced: replaced, Affected: confirmation, ArchiveDigest: staged.Digest}

	if req.Preview {
		return s.previewPackage(ctx, m, commit, req.RecommendedVersion, review)
	}
	if err := req.checkReview(review); err != nil {
		return result, err
	}
	result.Affected = confirmation
	if len(confirmation) != 0 && !req.Confirm {
		return result, &problem.ErrNeedsConfirm{Affected: confirmation}
	}
	if err := s.Catalog.CheckCycles(ctx, m, replaced); err != nil {
		return result, err
	}

	// 4. 先卸载被替换组件，再提交新包并沿用已启用的运行意图。
	wasEnabled := false
	for _, id := range replaced {
		unlockOld, acquired := s.lockPackage(id, req.FromPlugin)
		if !acquired {
			return result, problem.Precondition("component management is in progress: " + id)
		}
		enabled, readErr := s.Store.Enabled(ctx, id)
		if readErr == nil {
			readErr = s.Lifecycle.uninstall(ctx, id, PurgeNone, true)
		}
		unlockOld()
		if readErr != nil {
			return result, readErr
		}
		wasEnabled = wasEnabled || enabled
	}
	directory, err := staged.MoveTo(s.Catalog.PackageDir)
	if err != nil {
		return result, err
	}
	if err := s.Store.AddInstall(ctx, in); err != nil {
		return result, errors.Join(err, os.RemoveAll(directory))
	}
	if wasEnabled {
		if err := s.Lifecycle.EnableInstalled(ctx, in); err != nil {
			return result, err
		}
	}
	result, err = s.Inventory.describe(ctx, m.ID, PageOptions{})
	result.Affected = confirmation
	result.Warnings = staged.Warnings
	return result, err
}

// planInstallReplacement 列出安装前需卸载的同类组件，以及确认时要展示的依赖、实例和来源影响。
// allowReplace 为 false 时拒绝替换；开发组件始终拒绝替换。失败时不返回部分计划。
func (s *Installer) planInstallReplacement(ctx context.Context, in component.Install, allowReplace bool) (replaced, confirmation []string, err error) {
	installs, err := s.Store.Installs(ctx)
	if err != nil {
		return nil, nil, err
	}
	var group settings.AdapterSettings
	if in.Role == component.RoleAdapter {
		group = s.Settings.Settings().Adapters[in.AdapterID]
	}
	return replacementPlan(in, installs, allowReplace, group, func(old component.Install) ([]string, error) {
		return s.Catalog.Affected(ctx, old, "")
	})
}

// replacementPlan 从同一批安装记录和实例配置生成确认清单，只查询实际被替换组件的依赖方。
func replacementPlan(in component.Install, installs []component.Install, allowReplace bool, group settings.AdapterSettings, dependents func(component.Install) ([]string, error)) (replaced, confirmation []string, err error) {
	trusted := trust.MatchesSource(in.PluginID, in.Source) || knownSource(installs, in.Source)
	for _, old := range installs {
		if !replaces(in, old) {
			continue
		}
		if err := allowReplacement(old, allowReplace); err != nil {
			return nil, nil, err
		}
		replaced = append(replaced, old.PluginID)
		confirmation = append(confirmation, old.PluginID)
		if old.Role == component.RoleAdapter {
			instances := retainedInstances(old, group)
			slices.Sort(instances)
			confirmation = append(confirmation, instances...)
		}
		affected, err := dependents(old)
		if err != nil {
			return nil, nil, err
		}
		confirmation = append(confirmation, affected...)
	}

	if !trusted {
		confirmation = append(confirmation, "trust source: "+in.Source)
	}
	return replaced, confirmation, nil
}

// lock 获取安装和更新所需的管理锁，来自插件调用时仅尝试加锁以免阻塞父调用。
func (req Installation) lock(mutex *sync.Mutex) bool {
	if req.FromPlugin {
		return mutex.TryLock()
	}
	mutex.Lock()
	return true
}

// lockPackage 固定服务调用遇到竞争立即返回，避免和正在排空的组件互等。
func (s *Installer) lockPackage(id string, invocation bool) (func(), bool) {
	if invocation {
		return s.Locks.TryLock(id)
	}
	return s.Locks.Lock(id), true
}

// buildLog 返回源码构建的日志输出，未指定时丢弃输出。
func (req Installation) buildLog() io.Writer {
	if req.Output == nil {
		return io.Discard
	}
	return req.Output
}

// knownSource 沿用已卸载记录中用户确认过的来源。
func knownSource(installs []component.Install, source string) bool {
	return slices.ContainsFunc(installs, func(old component.Install) bool { return old.Source == source })
}

// replaces 仅单例角色和同一平台的 Adapter 互斥。
func replaces(in, old component.Install) bool {
	return !old.Uninstalled && in.Role == old.Role && (in.Role == component.RoleAgent || in.Role == component.RoleWebUI || in.Role == component.RoleAdapter && in.AdapterID == old.AdapterID)
}

// allowReplacement 即使已确认替换也保护开发组件。
func allowReplacement(old component.Install, allowReplace bool) error {
	if !allowReplace {
		return problem.Exists("component of the same kind is already installed: " + old.PluginID)
	}
	if old.Source == component.DevelopmentSource {
		return developmentError(old.PluginID)
	}
	return nil
}

// retainedInstances 列出仍归旧包所有、替换时保留但不会迁移的实例。
func retainedInstances(old component.Install, group settings.AdapterSettings) []string {
	if group.Package != "" && group.Package != old.PluginID {
		return nil
	}
	var confirmation []string
	for id := range group.Instances {
		confirmation = append(confirmation, "adapter instance (retained, not migrated): "+id)
	}
	return confirmation
}

// installUpdate 在安装锁内复用更新流程，保留这次上传、下载或构建的候选包。
func (s *Installer) installUpdate(ctx context.Context, req Installation, previous component.Install, staged *packages.Staged, commit string) (Package, error) {
	if previous.Source == component.DevelopmentSource {
		return Package{}, developmentError(previous.PluginID)
	}
	m := staged.Manifest
	affected, err := s.updateImpact(ctx, previous, m)
	if err != nil {
		return Package{}, err
	}
	review := packages.InstallReview{
		CurrentVersion: previous.Version, Downgrade: manifest.CompareVersions(m.Version, previous.Version) < 0,
		Affected: affected, ArchiveDigest: staged.Digest,
	}

	if req.Preview {
		return s.previewPackage(ctx, m, commit, req.RecommendedVersion, review)
	}
	if err := req.checkReview(review); err != nil {
		return Package{}, err
	}
	if len(affected) > 0 && !req.Confirm {
		return Package{}, &problem.ErrNeedsConfirm{Affected: affected}
	}
	if err := s.applyUpdate(ctx, previous, staged, false); err != nil {
		return Package{}, err
	}
	result, err := s.Inventory.describe(ctx, m.ID, PageOptions{})
	result.Warnings = staged.Warnings
	return result, err
}

// checkReview 拒绝将预览确认用于已变化的本地安装状态。未携带预览的直接安装沿用原有确认规则。
func (req Installation) checkReview(actual packages.InstallReview) error {
	if req.Expected == nil || req.Expected.Review == nil {
		return nil
	}
	expected := req.Expected.Review
	if !req.Build && !slices.Equal(expected.ArchiveDigest, actual.ArchiveDigest) {
		return problem.Precondition("package changed; review the installation again")
	}
	if expected.CurrentVersion != actual.CurrentVersion || !slices.Equal(expected.Replaced, actual.Replaced) || !slices.Equal(expected.Affected, actual.Affected) {
		return problem.Precondition("installation impact changed; review the installation again")
	}
	if !req.Confirm && actual.Downgrade {
		return problem.Precondition("installation requires confirmation")
	}
	return nil
}
