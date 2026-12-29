package slots

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/component/launch"
	"github.com/AlonaBot/AlonaBot/internal/core/host"
	"github.com/AlonaBot/AlonaBot/internal/core/idle"
	"github.com/AlonaBot/AlonaBot/internal/core/packages"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/core/supervisor"
)

// IdleCheckInterval 定义运行队列检查空闲组件的周期。
const IdleCheckInterval = time.Second

// IdleMode 返回组件对应的休眠运行形态，区分正式安装包、独立进程开发组件与同进程组件。
func (c *Controller) IdleMode(in component.Install) idle.Mode {
	if entry, ok := c.Registry.Development(in.PluginID); ok {
		if entry.RunInProcess != nil {
			return idle.ModeInProcess
		}
		return idle.ModeDevelopment
	}
	if in.UsesRouteSnapshot() {
		return idle.ModeInstalled
	}
	if in.Source == component.DevelopmentSource {
		return idle.ModeDevelopment
	}
	return idle.ModeInProcess
}

// SleepPolicy 读取已提交代次的休眠准入及同一份路由快照。
// 快照缺失或无效时随错误返回手动休眠的拒绝原因，供常驻模式的策略查询使用。
func (c *Controller) SleepPolicy(ctx context.Context, in component.Install, sleep settings.Sleep) (idle.Policy, component.RouteSnapshot, error) {
	directory, err := launch.InstalledDirectory(c.Registry.dir, in)
	if err != nil {
		return idle.Policy{}, component.RouteSnapshot{}, err
	}
	parsed, err := launch.InstalledManifest(in, directory)
	if err != nil {
		return idle.Policy{}, component.RouteSnapshot{}, err
	}
	return c.resolveSleep(ctx, in, sleep, parsed.Manifest)
}

// InspectSleep 返回组件的自动休眠准入与手动休眠资格，供管理查询使用；不启动组件，也接受开发组件。
// 缺少有效路由快照时返回错误；全局 always_on 下不需要快照，改为在手动休眠资格中标明 route_snapshot_unavailable。
func (c *Controller) InspectSleep(ctx context.Context, in component.Install) (idle.Policy, error) {
	var m *manifest.Manifest
	if entry, ok := c.Registry.Development(in.PluginID); ok {
		m = entry.Manifest
	}
	if m == nil {
		directory, err := launch.InstalledDirectory(c.Registry.dir, in)
		if err != nil {
			return idle.Policy{}, err
		}
		parsed, err := launch.InstalledManifest(in, directory)
		if err != nil {
			return idle.Policy{}, err
		}
		m = parsed.Manifest
	}
	sleep := c.settings.Settings().Sleep
	// 先按声明和设置判定，仅在允许手动休眠时读取路由。
	policy := idle.Resolve(sleep, m, c.IdleMode(in), nil)
	if policy.Suspension.Eligible {
		resolved, _, err := c.resolveSleep(ctx, in, sleep, m)
		switch {
		case err == nil:
			policy = resolved
		case policy.Reason == idle.ReasonAlwaysOn && resolved.Suspension.Reason == idle.ReasonRouteSnapshotUnavailable:
			policy.Suspension = resolved.Suspension
		default:
			return idle.Policy{}, err
		}
	}
	return policy, nil
}

// resolveSleep 使用已读取的清单与已提交路由计算资格，保留路由缺失的拒绝原因。
func (c *Controller) resolveSleep(ctx context.Context, in component.Install, sleep settings.Sleep, m *manifest.Manifest) (idle.Policy, component.RouteSnapshot, error) {
	if err := packages.CheckProtocol(m); err != nil {
		return idle.Policy{}, component.RouteSnapshot{}, err
	}

	snapshot, err := c.Registry.store.Component.ActiveRouteSnapshot(ctx, in.PluginID)
	if err != nil {
		var detail *validate.Error
		if errors.As(err, &detail) && detail.Code == pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION {
			return idle.Policy{Suspension: idle.Suspension{Reason: idle.ReasonRouteSnapshotUnavailable}}, component.RouteSnapshot{}, err
		}
		return idle.Policy{}, component.RouteSnapshot{}, err
	}
	return idle.Resolve(sleep, m, c.IdleMode(in), snapshot.Routes), snapshot, nil
}

// checkIdle 检查全部已安装的插件和 Agent，停止空闲时长已达标的组件。
// 单个组件出错不影响其他组件，错误合并返回。只能在运行队列的操作或循环中调用。
func (c *Controller) checkIdle(ctx context.Context, now time.Time) error {
	installs, err := c.Registry.store.Component.Installs(ctx)
	if err != nil {
		return err
	}
	sleep := c.settings.Settings().Sleep
	var result error
	for _, in := range installs {
		if !in.UsesRouteSnapshot() {
			continue
		}
		if err := c.idleComponent(ctx, in, sleep, now); err != nil {
			result = errors.Join(result, fmt.Errorf("idle plugin %s: %w", in.PluginID, err))
		}
	}
	return result
}

// idleComponent 判断一个组件此刻能否因空闲停止，能停止时发起停止。
func (c *Controller) idleComponent(ctx context.Context, in component.Install, sleep settings.Sleep, now time.Time) error {
	// 1. 获取当前运行状态、活动快照以及适用的休眠策略。
	runtime, err := c.Registry.store.Component.RuntimeStatus(ctx, in.PluginID)
	if err != nil {
		return err
	}
	activity := c.Bindings.waker.Activity(in.PluginID)
	policy, snapshot := idle.Policy{}, component.RouteSnapshot{}

	// 常驻、停用和已休眠的插件跳过策略读取，但仍执行第 2 步，否则冷启动记录会一直增长。
	if !in.Uninstalled && sleep.Mode != "always_on" && activity.Ready {
		enabled, err := c.Registry.store.Component.Enabled(ctx, in.PluginID)
		if err != nil {
			return err
		}
		if enabled {
			policy, snapshot, err = c.SleepPolicy(ctx, in, sleep)
			if err != nil {
				return err
			}
		}
	}

	// 2. 计入新的冷启动并判断能否停止，再让 Waker 删除已计入的记录。
	canStop := c.idle.CanStop(in.PluginID, policy, runtime, activity, now)
	c.Bindings.waker.AcknowledgeColdStarts(in.PluginID, activity.ColdStartSequence)
	if !canStop {
		return nil
	}

	// 3. 只停止仍与活动快照和路由代次相符的运行槽。
	return c.stopIdle(in.PluginID, activity, snapshot.GenerationID)
}

// stopIdle 按活动快照发起休眠停止；运行槽、Session、代次或活动已变化时保留原 Session 并返回 nil。
// 只能在运行队列的操作或循环中调用，且 activity 须已就绪。返回 nil 不代表已经停止，需要确认时读取持久运行状态。
func (c *Controller) stopIdle(id string, activity supervisor.ActivityStatus, generationID string) error {
	running := c.Registry.current(id)
	if running != nil && running.activity && running.instance.Session == activity.Session && generationID == running.instance.GenerationID {
		return c.stop(running, time.Now(), host.NewStopTiming(c.values), pb.StopReason_STOP_REASON_IDLE, &activity.LastActivityAt)
	}
	return nil
}

// suspensionRefusals 按手动休眠的拒绝原因给出接在组件名之后的说明。
var suspensionRefusals = map[string]string{
	idle.ReasonManifestRequiresResident: "cannot be suspended because its manifest requires it to stay running",
	idle.ReasonDevelopment:              "cannot be suspended because it is a development component",
	idle.ReasonInProcess:                "cannot be suspended because it runs in-process",
	idle.ReasonPolicyNever:              "cannot be suspended because its sleep policy is never",
}

// Suspend 让空闲的已安装插件或 Agent 立即休眠，返回常驻路由警告；已休眠时直接成功。
// 资格不符、未启用、未运行、忙碌或停止前活动变化时返回 FAILED_PRECONDITION，不中断进行中的工作。
// 空闲时长、最短运行时间和冷启动冷却只约束自动休眠，此处不检查。
func (c *Controller) Suspend(ctx context.Context, id string) (warnings []string, err error) {
	refuse := func(reason string) error {
		return &validate.Error{Code: pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, Message: fmt.Sprintf("component %s %s", id, reason)}
	}
	err = c.Queue.Do(ctx, func(ctx context.Context) error {
		// 1. 核对组件来源、启用意图和手动休眠资格。
		in, err := c.Registry.store.Component.GetInstall(ctx, id)
		if err != nil {
			return err
		}
		switch c.IdleMode(in) {
		case idle.ModeDevelopment:
			return refuse(suspensionRefusals[idle.ReasonDevelopment])
		case idle.ModeInProcess:
			return refuse(suspensionRefusals[idle.ReasonInProcess])
		}
		enabled, err := c.Registry.store.Component.Enabled(ctx, id)
		if err != nil {
			return err
		}
		if !enabled {
			return refuse("cannot be suspended because it is not enabled")
		}
		policy, snapshot, err := c.SleepPolicy(ctx, in, c.settings.Settings().Sleep)
		if err != nil {
			return err
		}
		if !policy.Suspension.Eligible {
			return refuse(suspensionRefusals[policy.Suspension.Reason])
		}
		warnings = policy.Suspension.Warnings

		// 2. 已休眠时直接成功，否则要求组件正在运行、就绪且没有活动引用。
		status, err := c.Registry.store.Component.RuntimeStatus(ctx, id)
		if err != nil {
			return err
		}
		if status.State == component.RuntimeSuspended {
			return nil
		}
		if status.State != component.RuntimeActive {
			return refuse(fmt.Sprintf("cannot be suspended because it is not running (state %s)", status.State))
		}
		activity := c.Bindings.waker.Activity(id)
		if !activity.Ready {
			return refuse("cannot be suspended because it is not ready to accept work; try again later")
		}
		if activity.References != 0 {
			return refuse(fmt.Sprintf("is busy with %d active operations; try again after they finish", activity.References))
		}

		// 3. 停止前若又有新活动，停止会取消且不返回错误，因此读取持久状态确认是否真正休眠；请求取消不影响确认。
		if err := c.stopIdle(id, activity, snapshot.GenerationID); err != nil {
			return err
		}
		status, err = c.Registry.store.Component.RuntimeStatus(context.WithoutCancel(ctx), id)
		if err != nil {
			return err
		}
		if status.State != component.RuntimeSuspended {
			return refuse(fmt.Sprintf("was not suspended because its activity or runtime state changed (state %s); try again later", status.State))
		}
		return nil
	})
	return warnings, err
}

// ApplySleep 应用已保存的休眠设置：唤醒正在休眠、但按新设置不该自动休眠的组件。
// 它先进入运行队列找出这些组件，再到队列外逐个等待唤醒，因为唤醒本身要使用队列；不能在运行队列的操作中调用。
// 部分组件失败时合并返回错误，其余组件照常唤醒，已保存的设置不回滚。
func (c *Controller) ApplySleep(ctx context.Context) error {
	// 1. 在运行循环内确定受新设置影响且需要唤醒的组件，保留逐项检查失败。
	var wake []string
	err := c.Queue.Do(ctx, func(ctx context.Context) error {
		installs, err := c.Registry.store.Component.Installs(ctx)
		if err != nil {
			return err
		}

		sleep := c.settings.Settings().Sleep
		var result error
		for _, in := range installs {
			if in.Uninstalled || !in.UsesRouteSnapshot() {
				continue
			}
			needed, err := c.sleepNeedsWake(ctx, in, sleep)
			if err != nil {
				result = errors.Join(result, fmt.Errorf("apply sleep for %s: %w", in.PluginID, err))
			} else if needed {
				wake = append(wake, in.PluginID)
			}
		}
		return result
	})

	// 2. 离开运行循环后等待唤醒，以便唤醒流程可以使用运行循环。
	for _, id := range wake {
		release, wakeErr := c.Bindings.waker.EnsureDependency(ctx, id, 0)
		if wakeErr != nil {
			err = errors.Join(err, fmt.Errorf("apply sleep for %s: %w", id, wakeErr))
			continue
		}
		release()
	}
	return err
}

// sleepNeedsWake 判断正在休眠的组件按新设置是否需要唤醒；无法读取其策略时把组件记为 FAILED 并返回错误。
func (c *Controller) sleepNeedsWake(ctx context.Context, in component.Install, sleep settings.Sleep) (bool, error) {
	enabled, err := c.Registry.store.Component.Enabled(ctx, in.PluginID)
	if err != nil || !enabled {
		return false, err
	}
	runtime, err := c.Registry.store.Component.RuntimeStatus(ctx, in.PluginID)
	if err != nil {
		return false, err
	}
	if runtime.State != component.RuntimeSuspended && runtime.State != component.RuntimeQuiescing {
		return false, nil
	}
	policy, _, err := c.SleepPolicy(ctx, in, sleep)
	if err != nil {
		return false, errors.Join(err, c.recordRuntime(ctx, in, component.RuntimeFailed, err.Error()))
	}
	return !policy.Eligible, nil
}
