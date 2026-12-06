package runtime

import (
	"context"
	"errors"
	"fmt"
	"time"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/host"
	"github.com/AlonaBot/AlonaBot/internal/core/idle"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
)

// IdleCheckInterval 定义运行队列检查空闲组件的周期。
const IdleCheckInterval = time.Second

// SleepPolicy 读取已提交代次的休眠准入及同一份路由快照。
func (c *Runtime) SleepPolicy(ctx context.Context, in state.Install, sleep settings.Sleep) (idle.Policy, state.RouteSnapshot, error) {
	directory, err := InstalledDirectory(c.dir, in)
	if err != nil {
		return idle.Policy{}, state.RouteSnapshot{}, err
	}
	parsed, err := InstalledManifest(in, directory)
	if err != nil {
		return idle.Policy{}, state.RouteSnapshot{}, err
	}
	snapshot, err := c.store.ActiveRouteSnapshot(ctx, in.PluginID)
	if err != nil {
		return idle.Policy{}, state.RouteSnapshot{}, err
	}
	return idle.Resolve(sleep, parsed.Manifest, in.UsesRouteSnapshot(), snapshot.Routes), snapshot, nil
}

// checkIdle 与管理操作共用运行循环；StopIdle 再在逐插件锁和活动门禁内复核。
func (c *Runtime) checkIdle(ctx context.Context, now time.Time) error {
	installs, err := c.store.Installs(ctx)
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

// idleComponent 计算一次休眠资格，再用当前槽复核 Session 与代次。
func (c *Runtime) idleComponent(ctx context.Context, in state.Install, sleep settings.Sleep, now time.Time) error {
	runtime, err := c.store.RuntimeStatus(ctx, in.PluginID)
	if err != nil {
		return err
	}
	activity := c.waker.Activity(in.PluginID)
	policy, snapshot := idle.Policy{}, state.RouteSnapshot{}
	// 常驻、停用和已休眠插件也消费启动记录，避免无人参与空闲停止时积累历史。
	if !in.Uninstalled && sleep.Mode != "always_on" && activity.Ready {
		enabled, err := c.store.Enabled(ctx, in.PluginID)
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
	canStop := c.idle.CanStop(in.PluginID, policy, runtime, activity, now)
	c.waker.AcknowledgeColdStarts(in.PluginID, activity.ColdStartSequence)
	if !canStop {
		return nil
	}
	running := c.current(in.PluginID)
	if running != nil && running.activity && running.instance.Session == activity.Session && snapshot.GenerationID == running.instance.GenerationID {
		return c.stop(running, time.Now(), host.NewStopTiming(c.values), pb.StopReason_STOP_REASON_IDLE, &activity.LastActivityAt)
	}
	return nil
}

// ApplySleep 在运行循环中读取生效策略和运行状态，在循环外逐个等待原代次唤醒。
// 保存成功后的部分唤醒失败一并返回，已保存设置继续生效。
func (c *Runtime) ApplySleep(ctx context.Context) error {
	var wake []string
	err := c.Do(ctx, func(ctx context.Context) error {
		installs, err := c.store.Installs(ctx)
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
	for _, id := range wake {
		release, wakeErr := c.waker.EnsureActive(ctx, id, 0)
		if wakeErr != nil {
			err = errors.Join(err, fmt.Errorf("apply sleep for %s: %w", id, wakeErr))
			continue
		}
		release()
	}
	return err
}

// sleepNeedsWake 判断已休眠实例是否因新策略需要恢复。
func (c *Runtime) sleepNeedsWake(ctx context.Context, in state.Install, sleep settings.Sleep) (bool, error) {
	enabled, err := c.store.Enabled(ctx, in.PluginID)
	if err != nil || !enabled {
		return false, err
	}
	runtime, err := c.store.RuntimeStatus(ctx, in.PluginID)
	if err != nil {
		return false, err
	}
	if runtime.State != state.RuntimeSuspended && runtime.State != state.RuntimeQuiescing {
		return false, nil
	}
	policy, _, err := c.SleepPolicy(ctx, in, sleep)
	if err != nil {
		return false, errors.Join(err, c.recordRuntime(ctx, in, state.RuntimeFailed, err.Error()))
	}
	return !policy.Eligible, nil
}
