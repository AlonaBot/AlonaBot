package router

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/AlonaBot/AlonaBot/contracts/debugapi"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/adapter"
	"github.com/AlonaBot/AlonaBot/internal/core/metrics"
	"github.com/AlonaBot/AlonaBot/internal/core/profile"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
	"github.com/AlonaBot/AlonaBot/internal/core/tracing"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
	"google.golang.org/protobuf/proto"
)

// Accounts 只读取账号登记。Pin 绑定当前实例，Resolve 沿用该绑定，避免同 ID 重连后切换目标。
type Accounts interface {
	Get(instanceID string) (adapter.Instance, bool)
	Pin(ctx context.Context, id string) (context.Context, adapter.Instance, bool)
	Resolve(ctx context.Context, id string) (adapter.Instance, bool)
}

// Options 提供事件分发限额与现有的路由依赖；限额使用 tune.Values 对应值。
type Options struct {
	MessageContent func() bool // nil 时显示摘要中的文字。
	Trace          tracing.Recorder
	// Agent 返回 Core 安装身份中当前 Agent 的 ID；nil 时沿用普通事件分发。
	Agent func(context.Context) (string, error)
	// PluginMetadata 返回组件 manifest 的名称与说明；nil 时目录省略这两个字段。
	PluginMetadata func(ctx context.Context, pluginID string) (name, description string, err error)
	MenuStore      *state.Store // 读取会话目录，并按账号持久化菜单模式、位置与聊天关系。
	Profiles       profile.Reader

	Dispatched     func(Dispatch)                                                                           // nil 时不记录分发结果；仅库模式测试套件装配。
	PreEvent       func(ctx context.Context, ev *pb.Event) (payload *pb.EventPayload, stop bool, err error) // nil 时跳过；返回载荷替换业务副本
	EnsureActive   func(ctx context.Context, pluginID string, payloadBytes int64) (release func(), err error)
	RequestTimeout time.Duration                                                                    // 从接纳或上一条同键分发结束时起算。
	Concurrency    int                                                                              // DISPATCH_CONCURRENCY
	QueueEvents    int                                                                              // DISPATCH_QUEUE_EVENTS
	QueueBytes     int64                                                                            // DISPATCH_QUEUE_BYTES
	Global         *wire.Budget                                                                     // 排队事件占用的 Core 全局预算；nil 时不限额
	Adapters       Accounts                                                                         // 账号查询与调试目标绑定
	SendReply      ReplySender                                                                      // usage 与自动回复发送
	Prepare        func(*pb.Event, Caller, *adapter.Definitions) (*pb.Event, error)                 // 按接收 Session 准备媒体；nil 时原样派发
	Buttons        func(ctx context.Context, ev *pb.Event) (pluginID, routeID string, err error)    // nil 时丢弃按钮点击
	Intercept      func(ctx context.Context, ev *pb.Event) (handled bool)                           // 入队前在锁外消费 Core 事件；nil 时跳过
	Policy         CommandPolicy                                                                    // nil 时仅按声明权限判定且不赋予 admin
	CommandState   func(context.Context, string, *pb.RouteDescriptor) (bool, *pb.Permission, error) // 菜单读取完整策略；nil 时使用注册描述。
	CommandNames   func(pluginID string) map[string][][]string                                      // nil 时使用声明；在 Router 锁内调用，不得做 I/O。
	Continuations  Continuations                                                                    // nil 时跳过延续与等待。
	Metrics        *metrics.Counters                                                                // nil 时关闭原因计数；全局接纳使用空插件 ID。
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

type dispatchKey struct{ instanceID, chatID, threadID, userID string }

// orderKey 与延续等待按相同的会话和平台用户区分事件，派生通知独立分发。
func orderKey(ev *pb.Event, recipient string) dispatchKey {
	target, userID := ev.GetTarget(), ev.GetActor().GetExternalUserId()
	if target == nil || userID == "" || recipient != "" || ev.GetEventType() == commandInvokedEvent {
		return dispatchKey{}
	}
	return dispatchKey{target.GetAdapterInstanceId(), target.GetChatId(), target.GetThreadId(), userID}
}

type queuedEvent struct {
	event   *trustedEvent
	bytes   int64
	readyAt time.Time // 从可竞争运行槽时起计入处理期限。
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

// Deliver 立即尝试接纳事件，不等待空闲链；条数、字节或全局预算不足时返回 ErrQueueFull，关闭后返回 ErrClosed。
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
			return adapter.ErrClosed
		}
		// 确认解析会查询插件身份，必须在锁外执行且无需等待派发槽。
		if r.intercept(ctx, ev) {
			r.logEvent(ctx, ev, "", "")
			r.publishDispatch(Dispatch{InstanceID: ev.GetAdapterInstanceId(), SourceEventID: ev.GetSourceEventId()})
			return nil
		}
	}

	// 2. 普通事件在锁下检查队列和全局预算，失败时保持未入队。
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		r.metrics.Add("", "event", "offline")
		return adapter.ErrClosed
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

	// 3. 固定来源、接收者和调用方期限后入队，运行链统一发布最终结果。
	r.observeMenuChatLocked(ev)
	event := retainEvent(ev)
	event.definitions = adapter.EventDefinitions(ctx)
	event.recipient = recipient
	event.key = orderKey(ev, recipient)
	event.deadline, _ = ctx.Deadline()
	r.queue = append(r.queue, queuedEvent{event: event, bytes: n, readyAt: time.Now()})
	r.queuedBytes += n
	r.stats.Accepted++
	r.stats.Queued++
	r.startLocked()
	return nil
}

// startLocked 在 mu 下按接纳顺序交接可运行事件。同键前驱占用运行槽时，后继留在队列并保留预算。
func (r *Router) startLocked() {
	for i := 0; r.started && !r.closed && r.stats.Running < r.concurrency && i < len(r.queue); {
		next := r.queue[i]
		if r.runningKeys[next.event.key] {
			i++
			continue
		}
		if next.event.key != (dispatchKey{}) {
			r.runningKeys[next.event.key] = true
		}
		if r.requestTimeout > 0 {
			deadline := next.readyAt.Add(r.requestTimeout)
			if next.event.deadline.IsZero() || deadline.Before(next.event.deadline) {
				next.event.deadline = deadline
			}
		}
		copy(r.queue[1:i+1], r.queue[:i]) // 只移动跳过的事件，队首出队无需搬移。
		r.queue[0] = queuedEvent{}        // 释放已出队快照，避免底层切片保留事件。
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
	ctx := r.trace.Context(r.ctx)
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
		r.recordDiagnostic(tracing.RootContext(ctx), event.dispatch, candidate{}, debugapi.PhaseAdmission, invocationError(err))
		slog.Debug(fmt.Sprintf("Discarded queued event %s because its processing budget ended: %v", event.retained.GetEventId(), err), "event_id", event.retained.GetEventId(), "error", err)
	} else {
		if event.retained.GetEventType() != commandInvokedEvent && event.retained.GetEventType() != "button.clicked" {
			r.logEvent(ctx, event.rebuild(), "", "")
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
	// 同键后继等整条分发链结束。Continue 已独立运行，不占用顺序键或分发槽。
	if event.key != (dispatchKey{}) {
		delete(r.runningKeys, event.key)
		for i, next := range r.queue {
			if next.event.key == event.key {
				r.queue[i].readyAt = time.Now()
				break
			}
		}
	}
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
		menuWorkers = r.menus.cancelAll()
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
