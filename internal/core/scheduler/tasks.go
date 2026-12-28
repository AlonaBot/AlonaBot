package scheduler

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"slices"
	"time"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/schedule"
	schedulestate "github.com/AlonaBot/AlonaBot/internal/core/state/schedule"
	"github.com/AlonaBot/AlonaBot/internal/shared/clock"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
)

// TaskStats 汇总本次 Core 的过期计数、当前缺少处理函数的实例和实际动态槽。
type TaskStats struct {
	Expired         uint64 // 本次 Core 因缺少处理函数而删除的到期一次性任务数。
	Unregistered    uint64
	Running, Queued int
}

type taskKey struct{ name, key string }
type registeredTask struct {
	definition schedulestate.Task
	trigger    schedule.Trigger // at 使用 definition.At；周期触发复用 contracts/schedule。
	timer      clock.Timer
	next       time.Time
	state      *jobState
	queued     bool
}
type queuedTask struct {
	task        *registeredTask
	scheduledAt time.Time
	ctx         context.Context    // nil 为自然到期，使用后台 context。
	result      chan triggerResult // nil 为自然到期；缓冲接收准入失败或 RPC 结果。
}

// TasksStats 返回该插件的动态任务诊断快照。
func (s *Scheduler) TasksStats(pluginID string) TaskStats {
	s.mu.Lock()
	defer s.mu.Unlock()
	plugin := s.plugins[pluginID]
	if plugin == nil {
		return TaskStats{}
	}
	stats := plugin.taskStats
	stats.Running = plugin.running
	if plugin.current != nil {
		stats.Queued = len(plugin.current.queue)
	}
	return stats
}

// restoreTask 从持久化定义重建任务触发器，返回解析错误及保留的定义。
func restoreTask(definition schedulestate.Task) (*registeredTask, error) {
	task := &registeredTask{definition: definition}
	var err error
	if definition.Interval != 0 {
		task.trigger, err = schedule.Interval(definition.Interval)
	} else if definition.Cron != "" {
		task.trigger, err = schedule.Cron(definition.Cron, definition.Timezone)
	}
	return task, err
}

// taskState 读取同一任务键的运行槽，首次访问时创建。调用方须持有 s.mu。
func (s *Scheduler) taskState(plugin *pluginJobs, key taskKey) *jobState {
	js := plugin.tasks[key]
	if js == nil {
		js = &jobState{}
		plugin.tasks[key] = js
	}
	return js
}

// armTask 替换下一次任务触发时间与定时器引用；与 tickTask 和 pump 共用 s.mu。
func (s *Scheduler) armTask(pluginID string, reg *registration, task *registeredTask, now time.Time) {
	next := task.definition.At
	if next.IsZero() {
		next = task.trigger.Next(task.definition.Anchor, now)
	} else if !next.After(now) {
		next = time.Time{}
	}
	task.next = next
	task.timer = nil
	if !next.IsZero() {
		task.timer = s.clock.AfterFunc(next.Sub(now), func() { s.tickTask(pluginID, reg, task, next) })
	}
}

// tickTask 确认任务仍属于同一次注册，再把到期任务放入队列。
func (s *Scheduler) tickTask(pluginID string, reg *registration, task *registeredTask, scheduledAt time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	plugin := s.plugins[pluginID]
	key := taskKey{task.definition.Name, task.definition.Key}
	if s.closed || plugin.current != reg || reg.tasks[key] != task || !task.next.Equal(scheduledAt) {
		return
	}
	now := s.now()
	if now.Before(scheduledAt) {
		s.armTask(pluginID, reg, task, now)
		return
	}
	s.armTask(pluginID, reg, task, now)
	if !s.canSchedule(reg) {
		return
	}
	if task.definition.At.IsZero() {
		next := task.trigger.Next(task.definition.Anchor, scheduledAt)
		if !next.IsZero() && !now.Before(next) {
			return
		} // 落后的周期只安排未来 tick。
	}
	if task.state.running != nil || task.queued {
		return
	}
	s.enqueue(reg, &queuedTask{task: task, scheduledAt: scheduledAt})
	s.pump(pluginID, plugin)
}

// enqueue 标记任务已排队，并按时间、任务名和键排序。
func (s *Scheduler) enqueue(reg *registration, queued *queuedTask) {
	queued.task.queued = true
	reg.queue = append(reg.queue, queued)
	slices.SortFunc(reg.queue, func(a, b *queuedTask) int {
		if c := a.scheduledAt.Compare(b.scheduledAt); c != 0 {
			return c
		}
		if c := cmp.Compare(a.task.definition.Name, b.task.definition.Name); c != 0 {
			return c
		}
		return cmp.Compare(a.task.definition.Key, b.task.definition.Key)
	})
}

// pump 只持锁操作库与运行记录；真正的 IPC 由新 goroutine 执行。
func (s *Scheduler) pump(pluginID string, plugin *pluginJobs) {
	// 1. 确认当前注册仍可调度，同键旧调用占槽时保留新实例，待释放后再派发。
	reg := plugin.current
	if s.closed || reg == nil || !s.canSchedule(reg) {
		return
	}

	for i := 0; plugin.running < s.concurrency && i < len(reg.queue); {
		queued := reg.queue[i]
		if queued.task.state.running != nil || !reg.ready && !queued.task.definition.At.IsZero() {
			i++
			continue
		}
		reg.queue = slices.Delete(reg.queue, i, i+1)
		task := queued.task
		task.queued = false
		key := taskKey{task.definition.Name, task.definition.Key}
		if reg.tasks[key] != task {
			continue
		}

		// 2. 一次性定义先事务删除；失败保留持久定义，记录错误并放弃本轮。
		if !task.definition.At.IsZero() {
			if err := s.store.Schedule.DeleteTask(context.Background(), pluginID, key.name, key.key); err != nil {
				slog.Error(fmt.Sprintf("Failed to delete one-time task %s of component %s before dispatch: %v", key.name, pluginID, err), "plugin_id", pluginID, "task_name", key.name, "key", key.key, "error", err)
				queued.reject(fmt.Errorf("delete one-time task before dispatch: %w", err))
				continue
			}
			if task.timer != nil {
				task.timer.Stop()
			}
			delete(reg.tasks, key)
		}

		// 3. 占用运行槽并派发。
		parent := queued.ctx
		if parent == nil {
			parent = context.Background()
		}
		ctx, cancel := context.WithCancel(parent)
		run := &jobRun{cancel: cancel, dynamic: true, key: key}
		if queued.result != nil {
			run.completed = func(id string, response wire.Response, err error) {
				queued.result <- triggerResult{runID: id, response: response, err: err}
			}
		}
		task.state.running = run
		plugin.running++

		job := &registeredJob{routeID: "task." + key.name, jobID: "task." + key.name, state: task.state}

		// 动态期限从派发时计算，ScheduledPayload 保留原定时间。
		go s.call(ctx, pluginID, reg, job, run, queued.scheduledAt, s.now(), &task.definition)
	}
}

// removeTask 停止指定任务的定时器并将它从注册表和等待队列移除。
func removeTask(reg *registration, key taskKey) {
	if task := reg.tasks[key]; task != nil {
		if task.timer != nil {
			task.timer.Stop()
		}
		task.queued = false
		delete(reg.tasks, key)
	}
	reg.queue = slices.DeleteFunc(reg.queue, func(q *queuedTask) bool {
		if q.task.definition.Name == key.name && q.task.definition.Key == key.key {
			q.reject(triggerError(pb.ErrorCode_ERROR_CODE_CANCELLED, "task instance replaced or cancelled"))
			return true
		}
		return false
	})
}
