package host

import (
	"context"
	"sync"
	"time"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/shared/tune"
)

// StopTiming 规定停止的时间预算；测试可注入更短的值。
type StopTiming struct {
	Drain    time.Duration // 冻结后最多排空的时间
	Total    time.Duration // 从 t0 起到终止进程树的总截止
	OnStopAt time.Duration // STOPPING 发出后留给 OnStop 与资源关闭的时间
}

// NewStopTiming 从生效调优值构造排空、总停止与 OnStop 预算。
func NewStopTiming(v tune.Values) StopTiming {
	return StopTiming{Drain: v.StopDrain, Total: v.StopTotal, OnStopAt: v.StopOnStop}
}

// Tree 抽象被停止插件的进程树，process.Process 满足此接口。
type Tree interface {
	// Exited 在领头进程退出并被回收后关闭；树内其他进程可能仍在运行。
	Exited() <-chan struct{}
	// WaitTree 等待树内全部进程退出直到 deadline，到期仍有进程时返回 false。
	WaitTree(deadline time.Time) (bool, error)
	// KillTree 终止整棵进程树，确认全部进程消失后才返回 nil。
	KillTree() error
}

// StopResult 记录一次停止的经过，便于诊断与测试。
type StopResult struct {
	Cancelled      bool      // STOPPING 前被已接纳工作撤销，实例继续使用原 Session。
	Drained        bool      // 在排空期限内完成了所有在途调用
	StoppingSentAt time.Time // 发出 STOPPING 的时刻（零值表示 Session 已关闭、未发送）
	StopDeadline   time.Time // STOPPING 携带的绝对截止
	Killed         bool      // 到总截止进程树仍未清空，终止了进程树
	// Err 保留清理和状态落盘的错误。
	Err        error
	CleanupErr error // 清理错误独立于状态落盘错误，保留旧运行槽。
	StateErr   error
	Exited     bool // 已取得运行入口返回或整棵进程树退出的证据。
}

// StopHooks 把其他业务入口接入同一次冻结与停止，回调共用本次停止预算。
type StopHooks struct {
	Frozen         func(drainDeadline time.Time) // 可选；冻结新派发并在绝对排空截止前等待在途业务
	BeforeStopping func() bool                   // 可选；与活动接纳共用门禁，false 撤销本次空闲停止。
	Stopping       func()                        // 可选；进入 STOPPING 时撤销映射与注册
}

// Stop 停用一个插件实例：从 t0 起冻结新根调用 → 最多排空 Drain → 取消剩余调用并发送唯一 STOPPING
// （截止为 min(t0+Total, 发送时刻+OnStopAt)）→ 等待整棵进程树退出，到 t0+Total 仍未清空则终止进程树。
// 清空后发布 Stopped；无法确认时保留 Stopping，StopResult.CleanupErr 给出原因。
func (in *Instance) Stop(t0 time.Time, reason pb.StopReason, tree Tree, timing StopTiming, hooks StopHooks) StopResult {
	in.stopMu.Lock()
	defer in.stopMu.Unlock()
	if in.stopResult.Exited {
		return in.stopResult
	}
	res := in.stopResult

	if in.State() != StateStopping {
		// 1. 冻结：从 t0 起拒绝新根调用，已接纳调用链的子调用仍可完成。
		if !in.state.CompareAndSwap(int32(StateActivated), int32(StateDraining)) {
			in.state.Store(int32(StateDraining)) // Activating/Degraded 等状态同样不再接单
		}
		drainDeadline := t0.Add(timing.Drain)
		if hooks.Frozen != nil {
			hooks.Frozen(drainDeadline)
		}

		// 2. 最多排空 Drain，等待两个方向的在途调用完成。
		total := t0.Add(timing.Total)
		drainCtx, cancel := context.WithDeadline(context.Background(), drainDeadline)
		res.Drained = in.Session.WaitIdle(drainCtx) == nil
		cancel()
		if hooks.BeforeStopping != nil && !hooks.BeforeStopping() {
			in.state.CompareAndSwap(int32(StateDraining), int32(StateActivated))
			res.Cancelled = true
			return res
		}

		// 3. 取消剩余调用，发送唯一 STOPPING，截止为 min(t0+Total, 发送时刻+OnStopAt)。
		in.Session.CancelOutbound(pb.CancelReason_CANCEL_REASON_SESSION_STOPPING)
		in.state.Store(int32(StateStopping))
		if hooks.Stopping != nil {
			hooks.Stopping()
		}
		now := time.Now()
		deadline := now.Add(timing.OnStopAt)
		if total.Before(deadline) {
			deadline = total
		}
		if err := in.Session.SendControl(pb.FrameKind_FRAME_KIND_STOPPING,
			&pb.Stopping{DeadlineUnixMs: deadline.UnixMilli(), Reason: reason}); err == nil {
			res.StoppingSentAt, res.StopDeadline = now, deadline
		}
	}

	// 4. 运行端与余留进程共用总截止；退出判定同时等待整棵进程树消失和领头进程回收。
	empty, err := tree.WaitTree(t0.Add(timing.Total))
	if err == nil && !empty {
		res.Killed, err = true, tree.KillTree()
	}
	if err == nil {
		<-tree.Exited()
	}
	res.Err = err
	_ = in.Session.Close()
	res.CleanupErr, res.Exited = res.Err, res.Err == nil
	if res.Exited {
		in.state.Store(int32(StateStopped))
	}
	in.stopResult = res
	return res
}

// ObserveExit 关闭断开的实例入口，只有退出证据成立时才发布 Stopped。
func (in *Instance) ObserveExit(exited bool) {
	in.stopMu.Lock()
	defer in.stopMu.Unlock()
	if in.State() == StateDegraded {
		return
	}
	if exited {
		in.stopResult.Exited = true
		in.stopResult.Err, in.stopResult.CleanupErr = nil, nil
		in.state.Store(int32(StateStopped))
	} else if !in.stopResult.Exited {
		in.state.Store(int32(StateStopping))
	}
}

// StopAll 并行停止多个实例（Core Shutdown），共享同一个 t0 与总截止，不逐个累加预算。
func StopAll(t0 time.Time, reason pb.StopReason, targets map[*Instance]Tree, timing StopTiming) map[*Instance]StopResult {
	var mu sync.Mutex
	out := make(map[*Instance]StopResult, len(targets))
	var wg sync.WaitGroup
	for in, tree := range targets {
		wg.Add(1)
		go func(in *Instance, tree Tree) {
			defer wg.Done()
			r := in.Stop(t0, reason, tree, timing, StopHooks{})
			mu.Lock()
			out[in] = r
			mu.Unlock()
		}(in, tree)
	}
	wg.Wait()
	return out
}

// RestartPolicy 实现有限恢复：窗口内第 Limit 次异常退出自动禁用；
// 正常退出与用户主动停用不重启；手动启用重置窗口。失败窗口只保存在内存中，禁用状态由调用方持久化。
type RestartPolicy struct {
	Window time.Duration // 计数异常退出的滑动窗口
	Limit  int           // 窗口内触发禁用的异常退出次数

	// mu 保护 failures。
	mu sync.Mutex
	// failures 记录每个插件窗口内异常退出的时刻。
	failures map[string][]time.Time
}

// NewRestartPolicy 从生效调优值构造异常退出的滑动窗口策略。
func NewRestartPolicy(v tune.Values) *RestartPolicy {
	return &RestartPolicy{Window: v.RestartWindow, Limit: v.RestartMaxCrashes, failures: map[string][]time.Time{}}
}

// Decision 表示一次进程退出后的处理决定。
type Decision int

const (
	DecisionNone    Decision = iota // 正常退出或用户停用：不重启
	DecisionRestart                 // 确认旧进程退出后启动新 Session
	DecisionDisable                 // 自动禁用并保留诊断
)

// OnExit 记录一次退出并给出决定。abnormal 为 false 表示正常退出（STOPPING 之后或退出码 0 且非崩溃）。
func (p *RestartPolicy) OnExit(pluginID string, abnormal bool, at time.Time) Decision {
	if !abnormal {
		return DecisionNone
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	kept := p.failures[pluginID][:0]
	for _, t := range p.failures[pluginID] {
		if at.Sub(t) < p.Window {
			kept = append(kept, t)
		}
	}
	kept = append(kept, at)
	p.failures[pluginID] = kept
	if len(kept) >= p.Limit {
		return DecisionDisable
	}
	return DecisionRestart
}

// Reset 在手动启用时清空失败窗口。
func (p *RestartPolicy) Reset(pluginID string) {
	p.mu.Lock()
	delete(p.failures, pluginID)
	p.mu.Unlock()
}
