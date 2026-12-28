// Package scheduler 持久保存静态调度状态与动态任务，并通过协议触发 scheduled Handler。
//
// [Scheduler] 分别用 plugin_id/job_id 和 plugin_id/name/key 保存静态与动态实际运行槽，
// 用本次 Attach 的注册保存定时器与到期队列；[Scheduler.Services] 提供任务和静态调度的固定服务。
// 超时结束 RPC 结果后仍保留槽，直到迟到响应或 [Scheduler.Released] 确认进程退出；
// 正常休眠保留计划，到期经注入的 Waker 等待新 Session；离线恢复时补执行已登记的到期一次性任务。
// 装配处负责激活后 [Scheduler.Attach]、业务入口就绪后 [Scheduler.Ready]、空闲停止时 [Scheduler.Suspend]、管理排空时 [Scheduler.Drain]、
// 撤销时 [Scheduler.Detach] 与退出后的 Released。
package scheduler

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log/slog"
	"sync"
	"time"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/schedule"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
	schedulestate "github.com/AlonaBot/AlonaBot/internal/core/state/schedule"
	"github.com/AlonaBot/AlonaBot/internal/core/tracing"
	"github.com/AlonaBot/AlonaBot/internal/shared/clock"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
	"google.golang.org/protobuf/proto"
)

const (
	invocationIDBytes    = 16
	handlerSchemaVersion = 1
	scheduledEventType   = "scheduled"
)

// Options 配置必填状态库、任务上限、调用期限与触发计算使用的时钟。
type Options struct {
	Trace            tracing.Recorder
	OnRun            func(runID, traceID string, explicit bool) // 调用插件前发布运行与 trace 归属。
	Clock            clock.Clock                                // nil 使用真实时钟；测试同时替换当前时间与所有定时器。
	Store            *state.Store                               // 与生产装配共用的 Core 状态库。
	TasksPerPlugin   int
	TaskPayloadBytes int64 // 参数 JSON 字节上限。
	TaskConcurrency  int
	JobTimeout       time.Duration    // 装配处传入 tune.Values.JobTimeout
	Now              func() time.Time // nil 时使用 time.Now
	// EnsureActive 可选；等待完整装配并取得活动引用。
	EnsureActive func(ctx context.Context, pluginID string, payloadBytes int64) (release func(), err error)
}

// JobStats 汇总同一 plugin_id/job_id 在本次 Core 运行期间的计数。
type JobStats struct {
	Runs, Skipped, TimedOut, Late uint64
	Running                       bool // 包含结果已超时或取消、实际执行尚未结束的调用
}

// Scheduler 并发安全地安排定时器、占用运行槽并记录任务统计。
// mu 串行化状态库操作、timer、服务和生命周期；IPC 在锁外执行。
type Scheduler struct {
	trace        tracing.Recorder
	onRun        func(string, string, bool)
	mu           sync.Mutex // 保护 plugins、注册定时器、jobState 与 jobRun
	store        *state.Store
	maxTasks     int
	payloadBytes int64
	concurrency  int
	jobTimeout   time.Duration
	ensureActive func(context.Context, string, int64) (func(), error)
	clock        clock.Clock
	now          func() time.Time
	plugins      map[string]*pluginJobs
	closed       bool
}

type pluginJobs struct {
	current   *registration // nil 表示已 Detach；jobs 的槽和统计仍保留
	tasks     map[taskKey]*jobState
	running   int // 动态实际执行数，包含超时与协作取消之后的在途调用。
	taskStats TaskStats
	jobs      map[string]*jobState
}

type registration struct {
	plugin     router.Plugin
	routes     []*pb.RouteDescriptor // 持久快照与在线注册共用的冻结路由。
	ready      bool                  // 一次性任务在派发前删除，须等业务入口就绪。
	suspended  bool                  // 休眠时 plugin 可为空，到期先经 Waker 绑定真实 Session。
	generation string
	names      map[string]bool
	tasks      map[taskKey]*registeredTask
	queue      []*queuedTask
	jobs       []*registeredJob
}

type registeredJob struct {
	routeID     string
	jobID       string
	description string // 保留声明的触发规则，供管理列表展示。
	trigger     schedule.Trigger
	timer       clock.Timer // 由 Scheduler.mu 保护，每次只安排一个未来 tick
	saved       schedulestate.Job
	next        time.Time
	state       *jobState // Attach 替换注册时仍共享同一 plugin_id/job_id 的运行槽
}

type jobState struct {
	lastAt  time.Time
	stats   JobStats
	running *jobRun
}

type jobRun struct {
	cancel    context.CancelFunc
	dynamic   bool
	delivery  router.Plugin // nil 表示尚在等待交付；实际调用固定归属本次 Session。
	timedOut  bool          // Late 可早于 Call 返回，两个路径在同一锁下只记一次超时
	key       taskKey
	completed func(string, wire.Response, error) // 显式触发的 RPC 结果；在锁外调用一次。
}

// New 创建独立的 Scheduler。
func New(opt Options) *Scheduler {
	if opt.Clock == nil {
		opt.Clock = clock.Real{}
	} else {
		opt.Now = opt.Clock.Now
	}
	if opt.Now == nil {
		opt.Now = time.Now
	}
	return &Scheduler{trace: opt.Trace, onRun: opt.OnRun, clock: opt.Clock, store: opt.Store, maxTasks: opt.TasksPerPlugin, payloadBytes: opt.TaskPayloadBytes, concurrency: opt.TaskConcurrency, jobTimeout: opt.JobTimeout, ensureActive: opt.EnsureActive, now: opt.Now, plugins: make(map[string]*pluginJobs)}
}

// Attach 为已通过 REGISTER 校验的路由绑定 Session；正常休眠保留已接纳项与未来定时器。
// 重建计划时，已到期的一次性任务按原定时间入队，旧实例的在途调用继续占用原运行槽。
func (s *Scheduler) Attach(ctx context.Context, p router.Plugin, activatedAt time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	// 正常休眠保留同一计划及已消费的一次性项；恢复清理未注册的过期项后交接 Session。
	var generation string
	if s.ensureActive != nil {
		var err error
		generation, err = s.store.Component.Active(ctx, p.PluginID())
		if err != nil {
			return err
		}
	}
	if plugin := s.plugins[p.PluginID()]; plugin != nil && plugin.current != nil {
		reg := plugin.current
		if reg.suspended && reg.generation == generation && equalRoutes(reg.routes, p.Routes()) {
			return s.resumeRegistration(ctx, p, plugin, reg)
		}
	}
	return s.attachRoutes(ctx, p.PluginID(), &registration{plugin: p, routes: p.Routes(), generation: generation}, activatedAt)
}

// attachRoutes 在持有 s.mu 时恢复持久计划，并在全部读取成功后发布注册与定时器。
func (s *Scheduler) attachRoutes(ctx context.Context, pluginID string, reg *registration, activatedAt time.Time) error {
	// 1. 所有读取与必要写入成功后，才替换本 Session 的定时器。
	savedJobs, err := s.store.Schedule.Jobs(ctx, pluginID)
	if err != nil {
		return err
	}
	tasks, err := s.store.Schedule.Tasks(ctx, pluginID, "")
	if err != nil {
		return err
	}
	saved := make(map[string]schedulestate.Job, len(savedJobs))
	for _, job := range savedJobs {
		saved[job.JobID] = job
	}
	reg.names, reg.tasks = make(map[string]bool), make(map[taskKey]*registeredTask)
	for _, route := range reg.routes {
		switch route.GetKind() {
		case pb.RouteKind_ROUTE_KIND_TASK:
			reg.names[route.GetTask().GetName()] = true
		case pb.RouteKind_ROUTE_KIND_SCHEDULE:
			spec := route.GetSchedule()
			trigger, err := schedule.FromSpec(spec)
			if err != nil {
				panic(err)
			} // REGISTER 已验证。
			job, exists := saved[spec.GetJobId()]
			interval := time.Duration(spec.GetIntervalMs()) * time.Millisecond
			if !exists || job.Interval != interval || (interval != 0 && job.Anchor.IsZero()) {
				job.PluginID, job.JobID, job.Interval = pluginID, spec.GetJobId(), interval
				job.Anchor = time.Time{}
				if interval != 0 {
					job.Anchor = activatedAt
				}
				if err := s.store.Schedule.SaveJob(ctx, job); err != nil {
					return err
				}
			}
			description := "cron " + spec.GetCron()
			if interval != 0 {
				description = "interval " + interval.String()
			}
			reg.jobs = append(reg.jobs, &registeredJob{routeID: route.GetRouteId(), jobID: spec.GetJobId(), description: description, trigger: trigger, saved: job})
		}
	}

	// 2. 仅清理缺少处理函数的到期一次性任务。
	now := s.now()
	plugin := s.plugins[pluginID]
	if plugin == nil {
		plugin = &pluginJobs{jobs: make(map[string]*jobState), tasks: make(map[taskKey]*jobState)}
		s.plugins[pluginID] = plugin
	}
	var unregistered uint64
	for _, task := range tasks {
		if !reg.names[task.Name] && !task.At.IsZero() && !task.At.After(now) {
			if err := s.store.Schedule.DeleteTask(ctx, pluginID, task.Name, task.Key); err != nil {
				return err
			}
			plugin.taskStats.Expired++
			slog.Warn(fmt.Sprintf("Discarded expired one-time task %s of component %s, scheduled for %s", task.Name, pluginID, task.At), "plugin_id", pluginID, "task_name", task.Name, "key", task.Key, "scheduled_at", task.At)
			continue
		}
		if !reg.names[task.Name] {
			unregistered++
			continue
		}
		registered, err := restoreTask(task)
		if err != nil {
			return err
		}
		reg.tasks[taskKey{task.Name, task.Key}] = registered
	}

	// 3. 发布注册并复用稳定键对应的实际槽；旧回调按 registration 身份失效。
	stopTimers(plugin.current)
	s.cancelWaiting(plugin)
	plugin.current = reg
	plugin.taskStats.Unregistered = unregistered
	for _, job := range reg.jobs {
		js := plugin.jobs[job.jobID]
		if js == nil {
			js = &jobState{}
			plugin.jobs[job.jobID] = js
		}
		job.state = js
		s.arm(pluginID, reg, job, now)
	}
	for key, task := range reg.tasks {
		task.state = s.taskState(plugin, key)
		if at := task.definition.At; !at.IsZero() && !at.After(now) {
			s.enqueue(reg, &queuedTask{task: task, scheduledAt: at})
			continue
		}
		s.armTask(pluginID, reg, task, now)
	}
	return nil
}

// resumeRegistration 将保留的定时器、队列与运行槽交给恢复后的 Session。
// 调用方须持有 s.mu；失败时保留原 Session 绑定，已删除的过期项仍计入统计。
func (s *Scheduler) resumeRegistration(ctx context.Context, p router.Plugin, plugin *pluginJobs, reg *registration) error {
	tasks, err := s.store.Schedule.Tasks(ctx, p.PluginID(), "")
	if err != nil {
		return err
	}
	now := s.now()
	var unregistered uint64
	for _, task := range tasks {
		// 已注册项仍由保留的定时器、队列和运行槽管理。
		if reg.names[task.Name] {
			continue
		}
		if !task.At.IsZero() && !task.At.After(now) {
			if err := s.store.Schedule.DeleteTask(ctx, p.PluginID(), task.Name, task.Key); err != nil {
				return err
			}
			plugin.taskStats.Expired++
			slog.Warn(fmt.Sprintf("Discarded expired one-time task %s of component %s, scheduled for %s", task.Name, p.PluginID(), task.At), "plugin_id", p.PluginID(), "task_name", task.Name, "key", task.Key, "scheduled_at", task.At)
			continue
		}
		unregistered++
	}
	plugin.taskStats.Unregistered = unregistered
	reg.plugin, reg.suspended, reg.ready = p, false, false
	return nil
}

// Ready 在 Runtime 发布业务入口后开放当前注册的一次性任务派发。
func (s *Scheduler) Ready(pluginID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if plugin := s.plugins[pluginID]; plugin != nil && plugin.current != nil && !plugin.current.ready {
		plugin.current.ready = true
		s.pump(pluginID, plugin)
	}
}

// Drain 停止该插件的新 tick，已经触发的调用继续等待实际响应或进程退出。
func (s *Scheduler) Drain(pluginID string) {
	s.Detach(pluginID)
}

// Detach 停止该插件的新触发，保留运行槽与统计。
func (s *Scheduler) Detach(pluginID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if plugin := s.plugins[pluginID]; plugin != nil {
		stopTimers(plugin.current)
		plugin.current = nil
		s.cancelWaiting(plugin)
		for key, task := range plugin.tasks {
			if task.running == nil {
				delete(plugin.tasks, key)
			}
		}
	}
}

// Released 在确认旧进程退出后释放其运行槽，保留已接入新 Session 的调用。
func (s *Scheduler) Released(pluginID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if plugin := s.plugins[pluginID]; plugin != nil {
		// 尚未交付的等待与活 Session 的调用继续保留，退出只清理旧 Session 的实际槽。
		for _, job := range plugin.jobs {
			if run := job.running; run != nil && run.delivery != nil && !run.delivery.Activated() {
				run.cancel()
				job.running = nil
			}
		}
		for key, task := range plugin.tasks {
			if run := task.running; run != nil && run.delivery != nil && !run.delivery.Activated() {
				run.cancel()
				task.running = nil
				plugin.running--
			}
			if task.running == nil && (plugin.current == nil || plugin.current.tasks[key] == nil) {
				delete(plugin.tasks, key)
			}
		}
		s.pump(pluginID, plugin)
	}
}

// Close 停止全部定时器，不等待在途调用；后续 Attach 不再安排触发。
func (s *Scheduler) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	for _, plugin := range s.plugins {
		stopTimers(plugin.current)
		plugin.current = nil
		s.cancelWaiting(plugin)
	}
}

// Stats 返回任务的累计计数与实际运行槽状态；未知任务返回零值。
func (s *Scheduler) Stats(pluginID, jobID string) JobStats {
	s.mu.Lock()
	defer s.mu.Unlock()
	if plugin := s.plugins[pluginID]; plugin != nil {
		if job := plugin.jobs[jobID]; job != nil {
			stats := job.stats
			stats.Running = job.running != nil
			return stats
		}
	}
	return JobStats{}
}

// stopTimers 停止注册持有的定时器并清空下次触发时间。
func stopTimers(reg *registration) {
	if reg == nil {
		return
	}
	for _, job := range reg.jobs {
		if job.timer != nil {
			job.timer.Stop()
		}
		job.next = time.Time{}
	}
	for _, task := range reg.tasks {
		if task.timer != nil {
			task.timer.Stop()
		}
		task.next = time.Time{}
		task.queued = false
	}
	for _, queued := range reg.queue {
		queued.reject(triggerError(pb.ErrorCode_ERROR_CODE_CANCELLED, "task registration stopped"))
	}
	reg.queue = nil
	reg.tasks = nil
}

// arm 只安排 Next 给出的未来 tick；调用方持有 s.mu。
func (s *Scheduler) arm(pluginID string, reg *registration, job *registeredJob, now time.Time) {
	job.next = time.Time{}
	job.timer = nil
	if job.saved.Paused {
		return
	}
	next := job.trigger.Next(job.saved.Anchor, now)
	job.next = next
	if !next.IsZero() {
		job.timer = s.clock.AfterFunc(next.Sub(now), func() { s.tick(pluginID, reg, job, next) })
	}
}

// tick 忽略已经失效的定时作业回调，安排下次运行并在本轮仍有效时尝试占用运行槽。
func (s *Scheduler) tick(pluginID string, reg *registration, job *registeredJob, scheduledAt time.Time) {
	// 1. 在锁内排除旧注册或已暂停的回调，为有效注册安排下一轮。
	s.mu.Lock()
	if s.closed || s.plugins[pluginID].current != reg || job.saved.Paused || !job.next.Equal(scheduledAt) {
		s.mu.Unlock()
		return // Stop 与已唤醒的回调可以交错，旧注册的 tick 在此失效。
	}
	now := s.now()
	s.arm(pluginID, reg, job, now)

	// 2. 为仍可执行的当前轮次登记运行槽。
	// 后续轮次已到或本轮期限已过时，旧回调只安排未来 tick，避免补跑和空占槽。
	next := job.trigger.Next(job.saved.Anchor, scheduledAt)
	if (!next.IsZero() && !now.Before(next)) || !now.Before(scheduledAt.Add(s.jobTimeout)) {
		s.mu.Unlock()
		return
	}
	if !s.canSchedule(reg) {
		s.mu.Unlock()
		return
	}
	if job.state.running != nil {
		job.state.stats.Skipped++
		s.mu.Unlock()
		return
	}

	ctx, cancel := context.WithCancel(context.Background())
	run := &jobRun{cancel: cancel}
	job.state.running = run
	job.state.stats.Runs++
	s.mu.Unlock()

	// 3. 释放调度锁后启动 RPC，允许不同作业并发执行。
	go s.call(ctx, pluginID, reg, job, run, scheduledAt, now, nil)
}

// scheduledRequest 统一派发与帧大小校验使用的完整载荷。
func scheduledRequest(job *registeredJob, scheduledAt, now time.Time, eventID, runID string, task *schedulestate.Task) *pb.HandlerRequest {
	event := &pb.Event{EventId: eventID, EventType: scheduledEventType,
		SourceKind: pb.EventSourceKind_EVENT_SOURCE_KIND_SCHEDULER, OccurredAtUnixMs: now.UnixMilli(),
		EventPayload: &pb.EventPayload{Kind: &pb.EventPayload_Scheduled{Scheduled: &pb.ScheduledPayload{
			JobId: job.jobID, RunId: runID, ScheduledAtUnixMs: scheduledAt.UnixMilli()}}}}
	if task != nil {
		payload := event.EventPayload.GetScheduled()
		payload.TaskName, payload.TaskKey, payload.TaskPayloadJson = task.Name, task.Key, task.PayloadJSON
	}
	return &pb.HandlerRequest{RouteId: job.routeID, Context: &pb.InvocationContext{Scopes: []string{"job"}}, Event: event}
}

// call 在无 Actor 和默认目标的上下文中派发定时 Handler，并关联本次运行槽。
func (s *Scheduler) call(ctx context.Context, pluginID string, reg *registration, job *registeredJob, run *jobRun, scheduledAt, now time.Time, task *schedulestate.Task) {
	defer run.cancel()

	ctx = tracing.RootContext(s.trace.Context(ctx))
	var runBytes [invocationIDBytes]byte
	rand.Read(runBytes[:])
	runID := hex.EncodeToString(runBytes[:])
	if s.onRun != nil {
		s.onRun(runID, wire.TraceID(ctx), run.completed != nil)
	}

	request := scheduledRequest(job, scheduledAt, now, wire.TraceID(ctx), runID, task)
	event := request.Event
	step := tracing.Step{Root: true, Category: tracing.Event, Operation: "task.run", Name: job.routeID, Source: pluginID, EventID: event.GetEventId(), EventType: event.GetEventType()}
	result := tracing.Record(ctx, step, func(ctx context.Context) taskResult {
		response, err := s.execute(ctx, pluginID, reg, job, run, scheduledAt, now, task, request)
		logResponse(pluginID, job.routeID, runID, response, err)
		return taskResult{response: response, err: err}
	}, func(result taskResult) tracing.Outcome { return tracing.Result(result.response, result.err) })
	if run.completed != nil {
		run.completed(runID, result.response, result.err)
	}
}

type taskResult struct {
	response wire.Response
	err      error
}

// execute 派发定时 Handler，并按真实响应、迟到响应或取消释放运行槽。
func (s *Scheduler) execute(ctx context.Context, pluginID string, reg *registration, job *registeredJob, run *jobRun, scheduledAt, now time.Time, task *schedulestate.Task, request *pb.HandlerRequest) (wire.Response, error) {
	// 1. 编码调用前已定稿的事件；编码错误仍走统一的运行槽释放。
	encoded, err := proto.Marshal(request)
	var response wire.Response

	// 2. 编码成功后才提交 RPC；编码失败也走下面的槽释放和错误记录路径。
	if err == nil {
		invocation := &router.Invocation{ProfileID: "default", Depth: 1, PluginID: pluginID, Event: request.Event, Scopes: []string{"job"}, RouteID: job.routeID}
		defer invocation.Begin()()
		deadline := scheduledAt.Add(s.jobTimeout)
		if task != nil {
			deadline = now.Add(s.jobTimeout)
		}
		ctx, cancel := clock.WithDeadline(ctx, s.clock, deadline)
		deadline, _ = ctx.Deadline()
		defer cancel()
		var plugin router.Plugin
		var release func()
		plugin, release, err = s.destination(ctx, pluginID, reg, job, run, int64(len(encoded)))
		if err == nil {
			// 等待引用覆盖实际调用包装取得引用的全过程，再由包装跟随 Late 收尾。
			defer release()
			response, err = plugin.Call(ctx, wire.Request{Target: job.routeID,
				Payload: wire.Payload{Encoding: pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF,
					SchemaID: validate.SchemaID(request), SchemaVersion: handlerSchemaVersion, Bytes: encoded},
				Deadline: deadline, Attach: invocation,
				Late: func(response wire.Response) {
					s.mu.Lock()
					defer s.mu.Unlock()
					if response.LocalErrorCode == pb.ErrorCode_ERROR_CODE_DEADLINE_EXCEEDED {
						markTimeout(job.state, run)
					}
					// 本地排队撤回只有公开错误，成功或带原始错误码的实际响应才计迟到。
					if response.Err == nil || response.RawErrorCode != pb.ErrorCode_ERROR_CODE_UNSPECIFIED {
						job.state.stats.Late++
					}
					s.releaseRun(pluginID, job.state, run)
				}})
		}
	}

	// 3. 对端已响应的错误也结束实际执行；本地超时、停止取消与断链继续保留槽。
	// 本地超时或取消由 Late 释放实际槽；断链由 Released 在确认进程树清空后释放。
	s.mu.Lock()
	code := wire.CodeOf(err)
	if response.RawErrorCode == pb.ErrorCode_ERROR_CODE_UNSPECIFIED && code == pb.ErrorCode_ERROR_CODE_DEADLINE_EXCEEDED {
		markTimeout(job.state, run)
	}
	if run.delivery == nil || response.RawErrorCode != pb.ErrorCode_ERROR_CODE_UNSPECIFIED || (code != pb.ErrorCode_ERROR_CODE_UNAVAILABLE && code != pb.ErrorCode_ERROR_CODE_CANCELLED && code != pb.ErrorCode_ERROR_CODE_DEADLINE_EXCEEDED) {
		s.releaseRun(pluginID, job.state, run)
	}
	s.mu.Unlock()
	return response, err
}

// markTimeout 与 releaseRun 都在 Scheduler.mu 下操作该次 run。
func markTimeout(job *jobState, run *jobRun) {
	if !run.timedOut {
		run.timedOut = true
		job.stats.TimedOut++
	}
}

// releaseRun 仅释放匹配本次调用的运行槽，避免迟到回调清除后继调用。调用方须持有 s.mu。
func (s *Scheduler) releaseRun(pluginID string, job *jobState, run *jobRun) {
	if job.running != run {
		return
	} // 旧回调只释放自身，Released 后不能清除新调用的槽。
	job.running = nil
	run.cancel()
	if run.dynamic {
		plugin := s.plugins[pluginID]
		plugin.running--
		if plugin.current == nil || plugin.current.tasks[run.key] == nil {
			delete(plugin.tasks, run.key)
		}
		s.pump(pluginID, plugin)
	}
}

// logResponse 记录定时 Handler 的失败及有效响应中的结果。
func logResponse(pluginID, routeID, runID string, response wire.Response, err error) {
	logger := slog.With("plugin_id", pluginID, "route_id", routeID, "run_id", runID)
	if err != nil {
		logger.Error(fmt.Sprintf("Scheduled handler %s of component %s failed: %v", routeID, pluginID, err), "error", err, "raw_error_code", response.RawErrorCode)
	}
	if response.Payload.SchemaID == "" {
		return
	}
	outcome := &pb.HandlerOutcome{}
	if response.Payload.Encoding != pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF || response.Payload.SchemaID != validate.SchemaID(outcome) || response.Payload.SchemaVersion != handlerSchemaVersion {
		logger.Error(fmt.Sprintf("Scheduled handler %s of component %s returned unsupported outcome schema %s at version %d", routeID, pluginID, response.Payload.SchemaID, response.Payload.SchemaVersion), "schema_id", response.Payload.SchemaID, "schema_version", response.Payload.SchemaVersion)
		return
	}
	if err := proto.Unmarshal(response.Payload.Bytes, outcome); err != nil {
		logger.Error(fmt.Sprintf("Failed to decode the outcome from scheduled handler %s of component %s: %v", routeID, pluginID, err), "error", err)
		return
	}
	logger.Debug(fmt.Sprintf("Scheduled handler %s of component %s completed with propagation %s", routeID, pluginID, outcome.GetPropagation()), "outcome", outcome)
}

// Now 返回调度计划与定时器共用的当前时间。
func (s *Scheduler) Now() time.Time { return s.now() }
