package idle

import (
	"slices"
	"time"

	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/core/supervisor"
	"github.com/AlonaBot/AlonaBot/internal/shared/tune"
)

// Controller 记录每个插件的冷启动次数和冷却期。它没有锁，只能在运行队列中使用。
type Controller struct {
	values  tune.Values
	plugins map[string]*coldStarts
}

type coldStarts struct {
	processed uint64      // 已计入的最后一个冷启动序号，避免同一次启动重复计数。
	recent    []time.Time // SleepColdStartWindow 内的冷启动时刻。
	until     time.Time   // 冷却期结束时刻，此前不因空闲停止插件。
}

// New 从本次 Core 生效调优值建立空闲决策器。
func New(values tune.Values) *Controller {
	return &Controller{values: values, plugins: make(map[string]*coldStarts)}
}

// CanStop 判断插件此刻能否因空闲停止：策略允许自动休眠、正在运行且已就绪、没有活动引用、
// 不在冷却期，并且运行时长和空闲时长都已达标。
// 它不是只读查询：每次调用都会计入快照中新的冷启动，SleepColdStartWindow 内超过 SleepColdStartMax 次时进入冷却期。
// 返回 true 只说明取快照时可以停止，之后可能又有新活动，因此必须用 [supervisor.Running.StopIdle] 停止，由它再核对一次。
func (c *Controller) CanStop(pluginID string, policy Policy, runtime component.RuntimeStatus, activity supervisor.ActivityStatus, now time.Time) bool {
	starts := c.plugins[pluginID]
	if starts == nil {
		starts = &coldStarts{}
		c.plugins[pluginID] = starts
	}

	// 1. 计入快照中新的冷启动。次数超过上限时开始冷却，冷却期从那次启动起持续一个窗口。
	// 冷却期内的启动只标记为已计入，不延长冷却期。
	first := activity.ColdStartSequence - uint64(len(activity.ColdStarts))
	for i, at := range activity.ColdStarts {
		sequence := first + uint64(i) + 1
		if sequence <= starts.processed {
			continue
		}
		starts.processed = sequence
		if at.Before(starts.until) {
			continue
		}
		starts.recent = slices.DeleteFunc(starts.recent, func(previous time.Time) bool {
			return at.Sub(previous) >= c.values.SleepColdStartWindow
		})
		starts.recent = append(starts.recent, at)
		if len(starts.recent) > c.values.SleepColdStartMax {
			starts.until = at.Add(c.values.SleepColdStartWindow)
			starts.recent = nil
		}
	}
	starts.recent = slices.DeleteFunc(starts.recent, func(at time.Time) bool {
		return now.Sub(at) >= c.values.SleepColdStartWindow
	})

	// 2. 核对资格、运行状态和时长。空闲时长从最后一次活动结束算起，修改策略不会重新计时。
	if !policy.Eligible || runtime.State != component.RuntimeActive || !activity.Ready || activity.References != 0 || now.Before(starts.until) {
		return false
	}
	duration, _ := time.ParseDuration(policy.EffectivePolicy) // Resolve 只发布 settings 已校验的正时长。
	return now.Sub(runtime.LastWakeAt) >= c.values.SleepMinUptime && now.Sub(activity.LastActivityAt) >= duration
}
