package component

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/candidate"
	"github.com/AlonaBot/AlonaBot/internal/core/config"
	"github.com/AlonaBot/AlonaBot/internal/core/packages"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
)

// PurgeScope 选择卸载后保留的数据与配置。
type PurgeScope int

const (
	// PurgeNone 保留数据、配置与来源绑定。
	PurgeNone PurgeScope = iota
	// PurgeData 删除代次、数据库与运行数据，保留配置和来源绑定。
	PurgeData
	// PurgeAll 同时删除配置与安装绑定。
	PurgeAll
)

// Enable 检查必需依赖并启动组件；静态 WebUI 只改变记录。
func (s *Lifecycle) Enable(ctx context.Context, id string) (err error) {
	defer problem.Finish(&err)
	doneWork, err := s.Gate.TryBeginWork()
	if err != nil {
		return err
	}
	defer doneWork()
	unlock := s.Locks.Lock(id)
	defer unlock()
	in, err := s.Catalog.Installed(ctx, id)
	if err != nil {
		return err
	}
	return s.EnableInstalled(ctx, in)
}

// EnableInstalled 校验组件声明与依赖后启用组件。
func (s *Lifecycle) EnableInstalled(ctx context.Context, in component.Install) error {
	m, err := s.Catalog.Manifest(ctx, in.PluginID)
	if err != nil {
		return err
	}
	if err := packages.CheckWebUIVersion(m); err != nil {
		return err
	}
	if err := s.Catalog.RequireDependencies(ctx, m); err != nil {
		return err
	}
	if (in.Role != component.RoleWebUI || in.Entrypoint != "") && s.State(in.PluginID) != "Activated" {
		if err := s.Process.Enable(ctx, in.PluginID); err != nil {
			return err
		}
	}
	if !in.UsesRouteSnapshot() {
		return s.Store.Component.SetEnabled(ctx, in.PluginID, true)
	}
	// Activated 可能早于业务绑定完成，启用写入与放行必须和 attach 串行。
	return s.Queue.Do(ctx, func(ctx context.Context) error {
		if err := s.Store.Component.SetEnabled(ctx, in.PluginID, true); err != nil {
			return err
		}
		s.Ready(in.PluginID)
		return nil
	})
}

// Disable 在明确确认依赖影响后停止组件，保留安装与数据。
func (s *Lifecycle) Disable(ctx context.Context, id string, confirm bool) (err error) {
	defer problem.Finish(&err)
	doneWork, err := s.Gate.TryBeginWork()
	if err != nil {
		return err
	}
	defer doneWork()

	// 1. 在组件锁内查找受影响的依赖方。有影响且未确认时返回确认要求。
	unlock := s.Locks.Lock(id)
	defer unlock()
	in, err := s.Catalog.Installed(ctx, id)
	if err != nil {
		return err
	}
	affected, err := s.Catalog.Affected(ctx, in, "")
	if err != nil {
		return err
	}
	if len(affected) != 0 && !confirm {
		return &problem.ErrNeedsConfirm{Affected: affected}
	}

	// 2. 停止有进程的组件后写入停用状态，再移除运行路由快照。
	if in.Role != component.RoleWebUI || in.Entrypoint != "" {
		if err := s.Process.StopManaged(ctx, id, pb.StopReason_STOP_REASON_DISABLE); err != nil {
			return err
		}
	}
	if err := s.Store.Component.SetEnabled(ctx, id, false); err != nil {
		return err
	}
	if s.RemoveRoutes != nil {
		s.RemoveRoutes(id)
	}
	return nil
}

// Restart 以当前 Active 建立新 Session，保持代次及其配置快照。
func (s *Lifecycle) Restart(ctx context.Context, id string) (err error) {
	defer problem.Finish(&err)
	doneWork, err := s.Gate.TryBeginWork()
	if err != nil {
		return err
	}
	defer doneWork()

	// 1. 锁定组件，排除静态 WebUI，并确认组件已启用且有 Active 代次。
	unlock := s.Locks.Lock(id)
	defer unlock()
	in, err := s.Catalog.Installed(ctx, id)
	if err != nil {
		return err
	}
	if in.Role == component.RoleWebUI && in.Entrypoint == "" {
		return problem.Precondition("webui has no process to restart")
	}
	enabled, err := s.Store.Component.Enabled(ctx, id)
	if err != nil {
		return err
	}
	active, err := s.Store.Component.Active(ctx, id)
	if err != nil {
		return err
	}
	if !enabled || active == "" {
		return problem.Precondition("restart requires an enabled component with an active generation")
	}

	// 2. 在同一次运行操作内交接新旧 Session。
	return s.Process.RestartManaged(ctx, id)
}

// Uninstall 停止组件，确认依赖与清理对象后删除选定范围的受管内容。
func (s *Lifecycle) Uninstall(ctx context.Context, id string, purge PurgeScope, confirm bool) (err error) {
	defer problem.Finish(&err)
	doneWork, err := s.Gate.TryBeginWork()
	if err != nil {
		return err
	}
	defer doneWork()
	if purge < PurgeNone || purge > PurgeAll {
		return problem.Invalid("invalid purge scope")
	}
	s.CatalogLock.Lock()
	defer s.CatalogLock.Unlock()
	// 与实例编辑采用同一锁顺序，清除 Adapter 配置时不会覆盖并发创建。
	s.InstanceLock.Lock()
	defer s.InstanceLock.Unlock()
	unlock := s.Locks.Lock(id)
	defer unlock()
	return s.uninstall(ctx, id, purge, confirm)
}

// uninstall 检查依赖和确认条件，卸载组件并按请求清理持久数据。
func (s *Lifecycle) uninstall(ctx context.Context, id string, purge PurgeScope, confirm bool) (err error) {
	// 1. 核对组件身份并计算卸载影响。未结束的 Journal 引用安装包时保留程序文件供恢复。
	in, err := s.Store.Component.GetInstall(ctx, id)
	if err != nil {
		return err
	}
	if in.Source == component.DevelopmentSource {
		return developmentError(id)
	}
	affected, err := s.Catalog.Affected(ctx, in, "")
	if err != nil {
		return err
	}

	pluginDir := filepath.Join(filepath.Dir(s.Catalog.PackageDir), "plugins", id)
	group, configured := s.Settings.Settings().Adapters[in.AdapterID]
	ownsInstances := configured && in.Role == component.RoleAdapter && (group.Package == id || group.Package == "" && !in.Uninstalled)
	packageDir := s.Catalog.Directory(in)
	packagePaths := []string{packageDir}
	journals, err := s.Store.Component.Journals(ctx, "")
	if err != nil {
		return err
	}
	for _, record := range journals {
		if record.Unfinished() && (record.PluginID == id || filepath.Clean(record.PackageDir) == filepath.Clean(packageDir)) {
			packagePaths = nil // 恢复既需要候选引用，也需要安装记录中的旧程序。
			break
		}
	}

	// 2. 按请求的清理范围列出受管理的状态和路径，在修改前向调用方确认实际影响。
	var paths []string
	if purge != PurgeNone {
		objects, err := s.Store.PurgeObjects(ctx, id, purge == PurgeAll)
		if err != nil {
			return err
		}
		if purge == PurgeAll {
			profileObjects, err := s.Store.Profile.PurgeObjects(ctx, id)
			if err != nil {
				return err
			}
			objects = append(objects, profileObjects...)
		}
		for _, object := range objects {
			affected = append(affected, id+":"+object)
		}

		// 预览与删除共用受管路径清单，插件工作目录中的其余文件归作者管理。
		paths = append(paths, filepath.Join(pluginDir, candidate.GenerationsDirectory), filepath.Join(filepath.Dir(s.Catalog.PackageDir), "plugin_data", id))
		if purge == PurgeAll {
			paths = append(paths, filepath.Join(pluginDir, config.SnapshotFile))
			affected = append(affected, id+":installation binding")
			if ownsInstances {
				for name := range group.Instances {
					affected = append(affected, "adapter instance: "+name)
				}
			}
		}
		for _, path := range slices.Concat(paths, packagePaths) {
			if _, err := os.Stat(path); err == nil {
				affected = append(affected, path)
			} else if !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
		if len(affected) == 0 {
			affected = append(affected, id+":managed data (empty)")
		}
	}

	slices.Sort(affected)
	if len(affected) > 0 && !confirm {
		return &problem.ErrNeedsConfirm{Affected: affected}
	}

	// 3. 保留迁移所需的旧清单，再固定 Adapter 实例归属并停止组件。
	if purge == PurgeNone && in.UsesRouteSnapshot() && len(packagePaths) != 0 {
		if err := s.retainActiveManifest(ctx, in, pluginDir, packageDir, journals); err != nil {
			return err
		}
	}

	if ownsInstances {
		if _, err := s.Settings.BindAdapter(in.AdapterID, id); err != nil {
			return err
		}
	}
	if in.Role != component.RoleWebUI || in.Entrypoint != "" {
		if err := s.Process.StopManaged(ctx, id, pb.StopReason_STOP_REASON_DISABLE); err != nil {
			return err
		}
	}

	if purge == PurgeAll && ownsInstances {
		saveErr := s.Settings.Update(func(doc *settings.Document) error { return doc.Delete([]string{"adapters", in.AdapterID}) })
		s.Adapters.SetDefaults(s.Settings.Settings().DefaultInstances())
		if _, retained := s.Settings.Settings().Adapters[in.AdapterID]; saveErr != nil && retained {
			return saveErr
		}
		// 设置已提交：完成剩余卸载，目录同步错误与后续错误一起返回。
		defer func() { err = errors.Join(saveErr, err) }()
		ctx = context.WithoutCancel(ctx)
		instances := make([]string, 0, len(group.Instances))
		for name := range group.Instances {
			instances = append(instances, name)
		}
		if err := s.ForgetInstances(ctx, id, instances); err != nil {
			return err
		}
	}

	// 4. 先删受管数据，再写入卸载状态并移除路由，最后删除未被恢复流程引用的程序文件。
	for _, path := range paths {
		if err := os.RemoveAll(path); err != nil {
			return err
		}
	}
	if err := s.Store.Uninstall(ctx, id, purge != PurgeNone, purge == PurgeAll); err != nil {
		return err
	}
	if s.RemoveRoutes != nil {
		s.RemoveRoutes(id)
	}

	for _, path := range packagePaths {
		if err := os.RemoveAll(path); err != nil {
			return err
		}
	}
	return nil
}

// retainActiveManifest 在移除程序包前保存 Active 代次的清单，重装后仍能核对迁移权限。
func (s *Lifecycle) retainActiveManifest(ctx context.Context, in component.Install, pluginDir, packageDir string, journals []component.Journal) error {
	active, err := s.Store.Component.Active(ctx, in.PluginID)
	if err != nil || active == "" {
		return err
	}
	for _, record := range journals {
		if record.PluginID != in.PluginID || record.Phase != component.JournalCommitted || record.NewGeneration != active || !bytes.Equal(record.BuildDigest, in.BuildDigest) {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(packageDir, "plugin.yaml"))
		if errors.Is(err, os.ErrNotExist) {
			return nil // 旧程序包已缺失，后续准备须显式批准未知的外部影响。
		}
		if err != nil {
			return fmt.Errorf("read active package manifest for uninstall: %w", err)
		}
		directory := filepath.Join(pluginDir, candidate.GenerationsDirectory, active)
		if err := os.MkdirAll(directory, 0o700); err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(directory, candidate.RetainedManifestFile), raw, 0o600)
	}
	return nil
}

// Pin 持久化允许更新的精确 SemVer，空串解除。
func (s *Lifecycle) Pin(ctx context.Context, id, constraint string) (err error) {
	defer problem.Finish(&err)
	doneWork, err := s.Gate.TryBeginWork()
	if err != nil {
		return err
	}
	defer doneWork()
	if constraint != "" && !manifest.ValidVersion(constraint) {
		return problem.Invalid("pin must be an exact SemVer version")
	}
	unlock := s.Locks.Lock(id)
	defer unlock()
	if _, err := s.Catalog.Installed(ctx, id); err != nil {
		return err
	}
	return s.Store.Component.SetPin(ctx, id, constraint)
}

// developmentError 构造受管操作无法用于开发组件的前置条件错误。
func developmentError(id string) error {
	return problem.Precondition("component is a development component: " + id)
}
