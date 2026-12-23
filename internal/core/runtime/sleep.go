package runtime

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/AlonaBot/AlonaBot/contracts/i18n"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
)

// RestoreSuspended 校验并水合休眠组件的路由、文案、操作与调度；当前策略要求常驻时返回 false。
// 失败时撤销定位和调度并持久记录 FAILED，调用方负责记录恢复错误。
func (c *Runtime) RestoreSuspended(ctx context.Context, in component.Install) (kept bool, err error) {
	defer func() {
		if err != nil {
			c.router.RemoveRouteSnapshot(in.PluginID)
			c.scheduler.Detach(in.PluginID)
			err = errors.Join(err, c.recordRuntime(context.WithoutCancel(ctx), in, component.RuntimeFailed, err.Error()))
		}
	}()

	// 1. 核对安装目录、清单、协议和已提交路由摘要，再验证包内 Schema 与文案。
	policy, snapshot, err := c.SleepPolicy(ctx, in, c.settings.Settings().Sleep)
	if err != nil {
		return false, err
	}
	directory, err := InstalledDirectory(c.dir, in)
	if err != nil {
		return false, err
	}
	resources, err := packageResources(directory)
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

	// 2. 当前设置要求常驻时交回普通恢复，休眠时先完整读取动态操作。
	if !policy.Eligible {
		return false, nil
	}
	operations, err := c.store.Component.ListOperations(ctx, in.PluginID)
	if err != nil {
		return false, fmt.Errorf("load suspended operation declarations: %w", err)
	}

	// 3. 发布同代次的查询快照，并以休眠注册恢复定时器，保持原运行状态。
	c.router.SetRouteSnapshot(in.PluginID, snapshot.GenerationID, snapshot.Routes)
	c.router.SetSnapshotCatalog(in.PluginID, catalog, c.settings.Settings().DefaultLocale)
	c.router.HydrateOperations(in.PluginID, operations)
	if err := c.scheduler.AttachSuspended(ctx, in.PluginID, snapshot.GenerationID, snapshot.Routes); err != nil {
		return false, fmt.Errorf("attach suspended scheduler: %w", err)
	}
	schemas.generation = snapshot.GenerationID
	c.schemas.Store(in.PluginID, schemas)
	c.scheduler.Ready(in.PluginID)
	slog.Info(fmt.Sprintf("Kept component %s suspended across restart", in.PluginID), "plugin_id", in.PluginID, "generation_id", snapshot.GenerationID)
	return true, nil
}
