package supervisor

import (
	"slices"
	"sync"
	"time"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/host"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
)

// activitySession 记录一代 Session 的接纳与停止状态，由 Waker.mu 保护。
type activitySession struct {
	running    *Running
	ready      bool
	stopping   bool
	idleStop   bool // 休眠期间即使进入 Draining 也拒绝新活动引用。
	references int
	endedAt    time.Time // 最近一次引用归零的时刻，初值为登记时刻。
}

// ActivityStatus 返回当前 Session 的活动快照，冷启动时刻由调用方独立持有。
type ActivityStatus struct {
	Session           *wire.Session
	Ready             bool // 当前 Session 完整绑定、存活且接纳新工作。
	References        int
	LastActivityAt    time.Time   // 当前 Session 最近一次引用归零，初值为登记时刻。
	ColdStarts        []time.Time // 尚未由空闲控制器确认消费的实际启动时刻。
	ColdStartSequence uint64      // ColdStarts 末项的启动序号；切片为空时仍保留总进度。
}

// Activity 返回插件此刻的活动快照；没有当前 Session 时只含冷启动记录。
// 返回后仍可能有新活动，需要据此停止时使用 [Running.StopIdle]。
func (w *Waker) Activity(pluginID string) ActivityStatus {
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.plugin(pluginID)
	status := ActivityStatus{ColdStarts: slices.Clone(p.coldStarts), ColdStartSequence: p.coldStartSequence}
	if s := p.current; s != nil {
		status.Session = s.running.Instance.Session
		status.Ready = s.ready && !s.stopping && s.active()
		status.References, status.LastActivityAt = s.references, s.endedAt
	}
	return status
}

// active 判断宿主已激活且 Session 尚未结束。
func (s *activitySession) active() bool {
	if s.running.Instance.State() != host.StateActivated {
		return false
	}
	select {
	case <-s.running.Instance.Session.Done():
		return false
	default:
		return true
	}
}

// started 登记冷启动次序与时间，并在释放等待锁后更新计数。
func (w *Waker) started(id string, at time.Time) {
	w.mu.Lock()
	p := w.plugin(id)
	p.coldStartSequence++
	p.coldStarts = append(p.coldStarts, at)
	w.mu.Unlock()
	w.count(id, "cold_start")
}

// AcknowledgeColdStarts 删除序号不超过 through 的冷启动记录，保留之后发生的启动。
// through 必须取自同一插件快照的 ColdStartSequence；只读取快照不会删除记录。
func (w *Waker) AcknowledgeColdStarts(pluginID string, through uint64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.plugin(pluginID)
	first := p.coldStartSequence - uint64(len(p.coldStarts))
	if through > first {
		p.coldStarts = slices.Clone(p.coldStarts[through-first:])
	}
}

// register 替换当前活动 Session 并清除上次启动错误；缺少活动时间时使用登记时刻。
func (w *Waker) register(r *Running, activity *activitySession) {
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.plugin(r.pluginID)
	activity.running = r
	if activity.endedAt.IsZero() {
		activity.endedAt = time.Now()
	}
	p.current = activity
	p.failure = nil
	p.notify()
}

// requestActivity 在 wire 接纳插件发来的请求时登记活动引用，早于 Handler 开始执行，避免两者之间插件被停止。
// 停止开始后只接受带父调用的请求，让排空中的调用可以完成，其余返回 UNAVAILABLE。
func (w *Waker) requestActivity(s *activitySession, in *wire.Inbound) (func(), *pb.ErrorInfo) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if s.stopping {
		phase := s.running.Instance.State()
		if in.ParentCallID == 0 || phase != host.StateActivated && phase != host.StateDraining {
			return nil, &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_UNAVAILABLE, SafeMessage: "plugin Session is no longer accepting requests"}
		}
	}
	return w.acquire(s), nil
}

// Ready 在装配方完成当前 Session 的全部绑定后开放等待者。
func (w *Waker) Ready(running *Running) {
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.plugin(running.pluginID)
	if p.current != nil && p.current.running == running && !p.current.stopping {
		p.current.ready = true
		p.notify()
	}
}

// AcquireActivity 为指定 Session 登记一份活动引用，工作结束后调用返回的函数释放，重复释放无效果。
// 它不会启动进程；Session 已被替换或不再接受工作时返回 UNAVAILABLE，释放函数为 nil。
// 普通停止的排空阶段仍可取得引用，因空闲停止时不可以。
func (w *Waker) AcquireActivity(pluginID string, session *wire.Session) (func(), error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.plugin(pluginID)
	if p.current == nil || p.current.running.Instance.Session != session {
		return nil, wakeError(pb.ErrorCode_ERROR_CODE_UNAVAILABLE, "plugin Session is no longer active")
	}
	current := p.current
	acceptedDrain := current.stopping && !current.idleStop && current.running.Instance.State() == host.StateDraining
	if !acceptedDrain && (current.stopping || !current.active()) {
		return nil, wakeError(pb.ErrorCode_ERROR_CODE_UNAVAILABLE, "plugin Session is no longer accepting activity")
	}
	return w.acquire(p.current), nil
}

// acquire 要求持有 w.mu；释放闭包幂等，且永远只扣减这次 Session 的计数。
func (w *Waker) acquire(s *activitySession) func() {
	s.references++
	var once sync.Once
	return func() {
		once.Do(func() {
			w.mu.Lock()
			defer w.mu.Unlock()
			s.references--
			if s.references == 0 {
				s.endedAt = time.Now()
			}
		})
	}
}

// stopping 登记 r 开始停止，成功后新请求改为等待下一个 Session。
// idle 为 false 时总是成功。idle 为 true 时先核对 r 仍是当前 Session、已就绪且没有活动引用；
// lastActivityAt 非 nil 时还要求最后一次活动结束时刻与它相同。核对不通过返回 false，不改变状态。
func (w *Waker) stopping(r *Running, idle bool, lastActivityAt *time.Time) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.plugin(r.pluginID)
	if p.current == nil || p.current.running != r {
		return !idle
	}
	s := p.current
	if idle && (s.stopping || !s.ready || !s.active() || s.references != 0 || lastActivityAt != nil && !s.endedAt.Equal(*lastActivityAt)) {
		return false
	}
	// 登记引用也要取得 w.mu，因此从这里开始不会再有新活动进入这个 Session。
	s.stopping, s.idleStop = true, idle
	p.notify()
	return true
}

// released 仅移除与释放对象一致的当前活动状态，并通知等待者。
func (w *Waker) released(r *Running) {
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.plugin(r.pluginID)
	if p.current != nil && p.current.running == r {
		p.current = nil
		p.notify()
	}
}
