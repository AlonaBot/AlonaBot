package router

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/AlonaBot/AlonaBot/contracts/debugapi"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/adapter"
	"github.com/AlonaBot/AlonaBot/internal/core/metrics"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
	"github.com/AlonaBot/AlonaBot/internal/core/tracing"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"google.golang.org/protobuf/proto"
)

// Options 提供事件分发限额与现有的路由依赖；限额使用 tune.Values 对应值。
type Options struct {
	MessageContent func() bool // nil 时显示摘要中的文字。
	Trace          *tracing.Store
	// Agent 返回 Core 安装身份中当前 Agent 的 ID；nil 时沿用普通事件分发。
	Agent func(context.Context) (string, error)
	// PluginMetadata 返回组件 manifest 的名称与说明；nil 时目录省略这两个字段。
	PluginMetadata func(ctx context.Context, pluginID string) (name, description string, err error)
	MenuStore      *state.Store // 读取会话目录，并按账号持久化菜单模式、位置与聊天关系。
	// Profile 按可信默认目标读取会话的配置文件与插件开关；nil 时使用 default。
	Profile func(ctx context.Context, pluginID string, target *pb.Target) (profileID string, enabled bool, err error)

	Dispatched func(Dispatch)                                                                           // nil 时不记录分发结果；仅库模式测试套件装配。
	PreEvent   func(ctx context.Context, ev *pb.Event) (payload *pb.EventPayload, stop bool, err error) // nil 时跳过；返回载荷替换业务副本
	// MessageConfig 返回本次消息会话的生效配置快照；错误供诊断，须省略配置值。
	MessageConfig  func(ctx context.Context, pluginID string, event *pb.Event) (json.RawMessage, error)
	EnsureActive   func(ctx context.Context, pluginID string, payloadBytes int64) (release func(), err error)
	RequestTimeout time.Duration                                                                 // 现有 REQUEST_TIMEOUT，从事件接纳时刻起算。
	Concurrency    int                                                                           // DISPATCH_CONCURRENCY
	QueueEvents    int                                                                           // DISPATCH_QUEUE_EVENTS
	QueueBytes     int64                                                                         // DISPATCH_QUEUE_BYTES
	Global         *wire.Budget                                                                  // 排队事件占用的 Core 全局预算；nil 时不限额
	Adapters       *adapter.Registry                                                             // 账号用户名查询
	Send           ServiceFunc                                                                   // usage 与自动回复发送
	Prepare        func(*pb.Event, Caller, *adapter.Definitions) (*pb.Event, error)              // 按接收 Session 准备媒体；nil 时原样派发
	Prefixes       func(ctx context.Context, target *pb.Target) ([]string, error)                // nil 时所有实例使用 ["/"]
	Buttons        func(ctx context.Context, ev *pb.Event) (pluginID, routeID string, err error) // nil 时丢弃按钮点击
	Intercept      func(ctx context.Context, ev *pb.Event) (handled bool)                        // 入队前在锁外消费 Core 事件；nil 时跳过
	Policy         CommandPolicy                                                                 // nil 时仅按声明权限判定且不赋予 admin
	CommandState   func(context.Context, string, *pb.RouteDescriptor) (bool, []string, error)    // 菜单读取完整策略；nil 时使用注册描述。
	CommandNames   func(pluginID string) map[string][][]string                                   // nil 时使用声明；在 Router 锁内调用，不得做 I/O。
	Continuations  Continuations                                                                 // nil 时跳过延续与等待。
	Metrics        *metrics.Counters                                                             // nil 时关闭原因计数；全局接纳使用空插件 ID。
}

// Continuations 接入 Handler 结束通知、入站等待匹配及插件释放。
type Continuations interface {
	Finished(inv *Invocation, ok bool)
	Match(ev *pb.Event, definitions *adapter.Definitions) bool
	Release(c Caller)
}

// Stats 记录本次 Router 运行的准入计数与当前链、等待事件数。
type Stats struct {
	Accepted, DroppedQueueFull, DroppedBudget, Expired uint64
	Running, Queued                                    int
}

type queuedEvent struct {
	event *trustedEvent
	bytes int64
}

// Stats 取得准入计数与运行状态的同一时刻快照。
func (r *Router) Stats() Stats {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.stats
}

// Start 开放队列派发；重复启动及关闭后的启动不产生新链。
func (r *Router) Start() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.started || r.closed {
		return
	}
	r.started = true
	r.startLocked()
}

// Deliver 立即尝试接纳事件，不等待空闲链；条数、字节或全局预算不足时返回 ErrQueueFull。
func (r *Router) Deliver(ctx context.Context, ev *pb.Event) error {
	return r.deliverTo(ctx, ev, "")
}

// deliverTo 将事件交给锁外拦截器或有界队列，recipient 非空时限定后续插件候选。
// 拦截消费立即发布一次无 Handler 的终态；排队事件由 run 完成观察，接纳失败保留原错误。
func (r *Router) deliverTo(ctx context.Context, ev *pb.Event, recipient string) error {
	// 1. 先检查调用存活和 Router 状态，确认消费无需等待派发槽。
	if err := ctx.Err(); err != nil {
		r.metrics.Add("", "event", "cancelled")
		return err
	}
	if r.intercept != nil && ev.GetEventType() != commandInvokedEvent {
		r.mu.Lock()
		closed := r.closed
		r.mu.Unlock()
		if closed {
			return errors.New("event router is closed")
		}
		// 确认解析会查询插件身份，必须在锁外执行且无需等待派发槽。
		if r.intercept(ctx, ev) {
			r.logEvent(ctx, ev)
			r.publishDispatch(Dispatch{InstanceID: ev.GetAdapterInstanceId(), SourceEventID: ev.GetSourceEventId()})
			return nil
		}
	}

	// 2. 普通事件在锁下检查队列和全局预算，失败时保持未入队。
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		r.metrics.Add("", "event", "offline")
		return errors.New("event router is closed")
	}
	n := int64(proto.Size(ev))
	if len(r.queue) >= r.queueEvents || r.queuedBytes+n > r.queueBytes {
		r.stats.DroppedQueueFull++
		reason := metrics.Reason("dropped_queue")
		if len(r.queue) < r.queueEvents {
			reason = "dropped_budget"
		}
		r.metrics.Add("", "event", reason)
		return adapter.ErrQueueFull
	}
	if !r.global.Acquire(n) {
		r.stats.DroppedBudget++
		r.metrics.Add("", "event", "dropped_budget")
		return adapter.ErrQueueFull
	}

	// 3. 固定来源、接收者和处理期限后入队，运行链统一发布最终结果。
	r.observeMenuChatLocked(ev)
	event := retainEvent(ev)
	event.definitions = adapter.EventDefinitions(ctx)
	event.recipient = recipient
	if r.requestTimeout > 0 {
		event.deadline = time.Now().Add(r.requestTimeout)
	}
	if deadline, ok := ctx.Deadline(); ok && (event.deadline.IsZero() || deadline.Before(event.deadline)) {
		event.deadline = deadline
	}
	r.queue = append(r.queue, queuedEvent{event: event, bytes: n})
	r.queuedBytes += n
	r.stats.Accepted++
	r.stats.Queued++
	r.startLocked()
	return nil
}

// startLocked 在 mu 下按 FIFO 交接事件；出队即释放等待预算，链在锁外执行。
func (r *Router) startLocked() {
	for r.started && !r.closed && r.stats.Running < r.concurrency && len(r.queue) > 0 {
		next := r.queue[0]
		r.queue[0] = queuedEvent{} // 释放已出队快照，避免底层切片保留事件。
		r.queue = r.queue[1:]
		r.queuedBytes -= next.bytes
		r.global.Release(next.bytes)
		r.stats.Queued--
		r.stats.Running++
		go r.run(next.event) // Session 读循环和接纳入口都不执行 Handler。
	}
}

// run 在可信事件的分发期限内根据事件类型启动分发，结束时收尾观测状态。
func (r *Router) run(event *trustedEvent) {
	// 1. 在分发前建立观测与事件期限，已超出预算的事件仅记录诊断。
	r.observe(event)
	ctx := tracing.WithStore(r.ctx, r.trace)
	if !event.deadline.IsZero() {
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, event.deadline)
		defer cancel()
	}

	if err := ctx.Err(); err != nil {
		reason := metrics.Reason("cancelled")
		if errors.Is(err, context.DeadlineExceeded) {
			reason = "expired"
			r.mu.Lock()
			r.stats.Expired++
			r.mu.Unlock()
		}
		r.metrics.Add("", "event", reason)
		r.recordDiagnostic(event.dispatch, candidate{}, nil, debugapi.PhaseAdmission, invocationError(err))
		slog.Debug(fmt.Sprintf("Discarded queued event %s because its processing budget ended: %v", event.retained.GetEventId(), err), "event_id", event.retained.GetEventId(), "error", err)
	} else {
		if event.retained.GetEventType() != commandInvokedEvent {
			r.logEvent(ctx, event.rebuild())
		}
		r.dispatch(ctx, event)
	}

	// 2. 完成事件的回调和诊断观测后释放运行槽，唤醒后续分发或关闭等待方。
	for _, finish := range event.finished {
		finish()
	}
	r.completeDispatch(event.dispatch)

	r.mu.Lock()
	defer r.mu.Unlock()
	r.stats.Running--
	if r.closed && r.stats.Running == 0 {
		close(r.drained) // 只有最后一条运行链通知 Close。
	}
	r.startLocked()
}

// Close 停止接纳并释放排队事件，等待运行链；ctx 到期则取消调用并等链退出，返回 ctx.Err()。
func (r *Router) Close(ctx context.Context) error {
	var menuWorkers []*commandSync

	// 1. 在接纳锁下丢弃等待事件，并记录本次调用是否需要等运行链。
	r.mu.Lock()
	if !r.closed {
		r.closed = true
		for id, state := range r.commandSyncs {
			menuWorkers = append(menuWorkers, state)
			state.cancel()
			delete(r.commandSyncs, id)
		}
		r.global.Release(r.queuedBytes)
		for range r.queue {
			r.metrics.Add("", "event", "offline")
		}
		r.queue = nil
		r.queuedBytes = 0
		r.stats.Queued = 0
		if r.stats.Running == 0 {
			close(r.drained)
		}
	}
	drained := r.stats.Running == 0
	r.mu.Unlock()
	defer func() {
		for _, worker := range menuWorkers {
			<-worker.done
		}
	}() // 关闭状态库前排空菜单的结果记账。
	if drained {
		r.cancel()
		return nil
	}

	// 2. 等待期间保留在途关联；排空与取消同时就绪时仍保留 ctx 错误。
	select {
	case <-r.drained:
		r.cancel()
		return ctx.Err()
	case <-ctx.Done():
		r.cancel()
		<-r.drained // 取消后仍等链退出，归还运行槽与在途关联。
		return ctx.Err()
	}
}
