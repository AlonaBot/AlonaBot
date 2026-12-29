package slots

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/AlonaBot/AlonaBot/contracts/i18n"
	"github.com/AlonaBot/AlonaBot/internal/core/component/launch"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
)

// RestoreSuspended 在 Core 重启后让组件继续休眠，不启动进程：校验安装包和路由快照，再恢复路由、文案、操作目录和定时任务。
// 当前设置不允许自动休眠时返回 false，由调用方按普通流程启动组件。
// 失败时撤销已恢复的路由和定时任务，并把组件记为 FAILED；调用方负责记录返回的错误。
func (c *Controller) RestoreSuspended(ctx context.Context, in component.Install) (kept bool, err error) {
	defer func() {
		if err != nil {
			c.Bindings.Router.RemoveRouteSnapshot(in.PluginID)
			c.Bindings.Scheduler.Detach(in.PluginID)
			err = errors.Join(err, c.recordRuntime(context.WithoutCancel(ctx), in, component.RuntimeFailed, err.Error()))
		}
	}()

	// 1. 核对安装目录、清单、协议和已提交路由摘要，再验证包内 Schema 与文案。
	policy, snapshot, err := c.SleepPolicy(ctx, in, c.settings.Settings().Sleep)
	if err != nil {
		return false, err
	}
	directory, err := launch.InstalledDirectory(c.Registry.dir, in)
	if err != nil {
		return false, err
	}
	resources, err := launch.PackageResources(directory)
	if err != nil {
		return false, err
	}
	schemas, err := optionSchemas(resources)
	if err != nil {
		return false, err
	}
	catalog, problems := i18n.Parse(resources.I18n)
	if len(problems) != 0 {
		return false, fmt.Errorf("installed message catalog: %v", problems)
	}

	// 2. 当前设置要求常驻时返回 false，由调用方按普通流程启动；允许休眠时先完整读取动态操作。
	if !policy.Eligible {
		return false, nil
	}
	operations, err := c.Registry.store.Component.ListOperations(ctx, in.PluginID)
	if err != nil {
		return false, fmt.Errorf("load suspended operation declarations: %w", err)
	}

	// 3. 发布同代次的查询快照，并以休眠注册恢复定时器，保持原运行状态。
	c.Bindings.Router.SetRouteSnapshot(in.PluginID, snapshot.GenerationID, snapshot.Routes)
	c.Bindings.Router.SetSnapshotCatalog(in.PluginID, catalog, c.settings.Settings().DefaultLocale)
	c.Bindings.Router.HydrateOperations(in.PluginID, operations)
	if err := c.Bindings.Scheduler.AttachSuspended(ctx, in.PluginID, snapshot.GenerationID, snapshot.Routes); err != nil {
		return false, fmt.Errorf("attach suspended scheduler: %w", err)
	}
	schemas.generation = snapshot.GenerationID
	c.Registry.schemas.Store(in.PluginID, schemas)
	c.Bindings.Scheduler.Ready(in.PluginID)
	slog.Info(fmt.Sprintf("Kept component %s suspended across restart", in.PluginID), "plugin_id", in.PluginID, "generation_id", snapshot.GenerationID)
	return true, nil
}
