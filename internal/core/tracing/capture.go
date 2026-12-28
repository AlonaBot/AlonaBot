// Package tracing 采集 Core 调用步骤，并独立保存步骤、摘要和原始日志位置。
package tracing

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/AlonaBot/AlonaBot/contracts/message"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/logging"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
)

// Category 区分调用入口及其派生步骤。
type Category string

const (
	// Command 表示命令入口或 Handler。
	Command Category = "command"
	// Event 表示事件或定时入口。
	Event Category = "event"
	// Continuation 表示延续 Handler。
	Continuation Category = "continuation"
	// Wait 表示延续或工具确认的等待。
	Wait Category = "wait"
	// Service 表示固定服务或跨组件 Service。
	Service Category = "service"
	// Hook 表示参与事件或发送的 Hook。
	Hook Category = "hook"
	// Tool 表示工具调用。
	Tool Category = "tool"
	// Send 表示平台发送、编辑或撤回。
	Send Category = "send"
)

// Status 描述步骤的业务观察结果。
type Status string

const (
	// Running 表示存在开始观察。
	Running Status = "running"
	// Succeeded 表示观察到正常完成。
	Succeeded Status = "succeeded"
	// Failed 表示观察到失败，reason 可进一步说明超时。
	Failed Status = "failed"
	// Denied 表示策略或用户拒绝。
	Denied Status = "denied"
	// Canceled 表示调用取消。
	Canceled Status = "canceled"
	// Interrupted 表示无法观察结束。
	Interrupted Status = "interrupted"
)

// Step 记录可公开的步骤身份，禁止传入载荷或用户文本。
type Step struct {
	StartedAt time.Time // 入口先决定是否采集时，保留实际开始时间。
	Root      bool      // Core 独立起点，忽略当前父步骤。
	Category  Category
	Operation string
	Name      string
	Source    string
	EventID   string
	EventType string
	Target    string
}

// Outcome 保留错误码和结果形态，无业务载荷。
type Outcome struct {
	Status                                    Status
	Code                                      pb.ErrorCode
	Reason, Phase                             string
	Partial                                   bool
	UnknownEnd                                bool
	Source, Name, Target                      string
	Receipt                                   int32
	Accepted, Rejected, Unknown, NotAttempted uint32
}

// Result 根据实际业务结果和本地传输证据形成步骤终态。
func Result(response wire.Response, err error) Outcome {
	code := response.Err.GetCode()
	if code == pb.ErrorCode_ERROR_CODE_UNSPECIFIED {
		code = wire.CodeOf(err)
	}
	if response.Disconnected {
		return Outcome{Status: Interrupted, Code: code, Reason: "session_disconnected", UnknownEnd: response.Unobserved}
	}
	switch {
	case code == pb.ErrorCode_ERROR_CODE_DEADLINE_EXCEEDED || errors.Is(err, context.DeadlineExceeded):
		return Outcome{Status: Failed, Code: pb.ErrorCode_ERROR_CODE_DEADLINE_EXCEEDED, Reason: "timeout", Partial: response.Payload.SchemaID != "", UnknownEnd: response.Unobserved}
	case code == pb.ErrorCode_ERROR_CODE_CANCELLED || errors.Is(err, context.Canceled):
		return Outcome{Status: Canceled, Code: pb.ErrorCode_ERROR_CODE_CANCELLED, Partial: response.Payload.SchemaID != "", UnknownEnd: response.Unobserved}
	case code == pb.ErrorCode_ERROR_CODE_PERMISSION_DENIED:
		return Outcome{Status: Denied, Code: code, Partial: response.Payload.SchemaID != ""}
	case response.Err != nil || err != nil:
		return Outcome{Status: Failed, Code: code, Partial: response.Payload.SchemaID != ""}
	default:
		return Outcome{Status: Succeeded}
	}
}

// Span 持有不可变的步骤身份；根单独持有派生引用及调用最终结果。
type Span struct {
	store             *Store
	step              Step
	id, trace, parent string
	started           int64
	root              *Span
	rootRow           bool
	coreRoot          bool
	ended             atomic.Bool
	gap               atomic.Bool
	deltas            atomic.Uint64
	remoteEnd         atomic.Uint64
	terminal          atomic.Pointer[mutation]
	lostTerminal      atomic.Bool
	registered        atomic.Bool
	recorded          bool        // 仅写入协程访问，周期作业已确认需要入库。
	storedEnd         bool        // 仅写入者访问，防止迟到阶段重新登记已结束的步骤。
	claim             *traceClaim // 仅写入协程访问，事务成功后固定根归属。
	finishMu          sync.Mutex
	references        int
	outcome           Outcome
	continuation      Outcome
}

// Recorder 绑定业务入口所属的 Core，持久化存储可关闭。
type Recorder struct {
	Store  *Store
	Output *logging.Output
}

// Context 在执行入口固定所属 Core；无持久化存储时仍绑定其日志输出。
func (r Recorder) Context(ctx context.Context) context.Context {
	if r == (Recorder{}) {
		return ctx
	}
	return logging.WithCapture(ctx, r)
}

// LogOutput 返回本次 Core 的日志出口。
func (r Recorder) LogOutput() *logging.Output { return r.Output }

// recorderFrom 读取业务入口绑定的 Core，未绑定时返回零值。
func recorderFrom(ctx context.Context) Recorder {
	recorder, _ := logging.CaptureFrom(ctx).(Recorder)
	return recorder
}

// From 读取当前 Core 步骤，不接受组件载荷中声明的标识。
func From(ctx context.Context) *Span {
	span, _ := wire.CallTraceFrom(ctx).(*Span)
	return span
}

// start 冻结步骤字段并把初始状态放入非阻塞队列。
func start(ctx context.Context, step Step) (context.Context, *Span) {
	parent := From(ctx)
	store := recorderFrom(ctx).Store
	if parent != nil {
		store = parent.store
	}
	if store == nil || !store.accepting.Load() {
		return ctx, nil
	}

	var id [16]byte
	rand.Read(id[:])
	now := time.Now()
	started := step.StartedAt
	if started.IsZero() {
		started = now
	}
	span := &Span{store: store, step: step, id: hex.EncodeToString(id[:]), started: started.UnixNano()}
	if step.Root || parent == nil {
		span.trace = wire.TraceID(ctx)
		span.root = span
		span.rootRow = true
		span.coreRoot = step.Root
		span.references = 1
	} else {
		span.root, span.parent, span.trace = parent.root, parent.id, parent.trace
		span.root.retain()
	}
	span.store.offer(mutation{span: span, observed: now.UnixNano()})
	return wire.WithCallTrace(ctx, span), span
}

// SpanID 返回稳定的 Core 步骤标识。
func (s *Span) SpanID() string { return s.id }

// LogRecovery 返回可写入日志文件的 Core 根标识及追踪库代次。
func (s *Span) LogRecovery() (string, string) {
	if !s.root.coreRoot {
		return "", ""
	}
	return s.trace, s.store.epoch
}

// BindCall 保存可信 Session 和 Core 出站 call ID 的关联。
func (s *Span) BindCall(sessionID []byte, callID uint64) {
	s.store.offer(mutation{span: s, session: hex.EncodeToString(sessionID), call: callID, observed: time.Now().UnixNano()})
}

// Retain 保留根直到异步派生边界实际结束。
func (s *Span) Retain() func() {
	if s == nil {
		return func() {}
	}
	s.root.retain()
	return s.root.release
}

// retain 由仍持有根的调用增加一个引用。
func (s *Span) retain() {
	s.finishMu.Lock()
	s.references++
	s.finishMu.Unlock()
}

// release 在最后一个引用归还后写入根终态。
func (s *Span) release() {
	s.finishMu.Lock()
	s.references--
	final := s.references == 0
	outcome := s.outcome
	if outcome.Status == Succeeded && s.continuation.Status != "" {
		outcome = s.continuation
	}
	s.finishMu.Unlock()
	if final {
		s.finish(outcome)
	}
}

// Phase 更新等待或延续的公开阶段，空步骤时不采集。
func (s *Span) Phase(phase, eventID string) {
	if s != nil {
		s.store.offer(mutation{span: s, phase: phase, matched: eventID, observed: time.Now().UnixNano()})
	}
}

// AcceptDelta 只累计已收到 ACK 的增量，不保存流内容。
func (s *Span) AcceptDelta() {
	if s != nil {
		s.deltas.Add(1)
		s.store.offer(mutation{span: s, delta: true, observed: time.Now().UnixNano()})
	}
}

// End 保存最终观测并释放根引用；同一步骤仅结束一次。
func (s *Span) End(outcome Outcome) {
	if s == nil || !s.ended.CompareAndSwap(false, true) {
		return
	}
	if evidence := s.remoteEnd.Load(); evidence != 0 && outcome.Status != Succeeded && uint64(outcome.Code) == evidence>>2 {
		outcome.UnknownEnd = evidence&1 != 0
		if evidence&2 != 0 {
			outcome.Status, outcome.Reason = Interrupted, "session_disconnected"
		}
	}
	if s.rootRow {
		s.finishMu.Lock()
		s.outcome = outcome
		s.finishMu.Unlock()
	} else {
		if s.registered.Load() {
			s.root.finishMu.Lock()
			s.root.continuation = outcome
			s.root.finishMu.Unlock()
		}
		s.finish(outcome)
	}
	s.root.release()
}

// Target 返回经调用方核对的会话位置，省略所有业务内容。
func Target(target *pb.Target) string {
	if target.GetChatId() == "" {
		return target.GetAdapterInstanceId()
	}
	return message.SessionFromProto(target)
}

// RegisterContinuation 允许已登记的延续将实际终态传给根调用。
func (s *Span) RegisterContinuation() {
	if s != nil {
		s.registered.Store(true)
	}
}

// finish 保存终态引用，写入者仅在已提交开始但丢失终态时回补。
func (s *Span) finish(outcome Outcome) {
	entry := mutation{span: s, outcome: outcome, observed: time.Now().UnixNano()}
	s.terminal.Store(&entry)
	s.store.offer(entry)
}

// ObserveResponse 保留实际 Wire 观测，增量 ACK 的传输结果不覆盖 Service 终态。
func (s *Span) ObserveResponse(target string, response wire.Response) {
	if target == wire.ServiceStreamDelta {
		return
	}
	evidence := uint64(response.Err.GetCode()) << 2
	if response.Unobserved {
		evidence |= 1
	}
	if response.Disconnected {
		evidence |= 2
	}
	s.remoteEnd.Store(evidence)
}

// Receipt 读取平台回执的状态和计数，不复制 ID、正文及返回字段。
func Receipt(response wire.Response, result *pb.SendResult) Outcome {
	out := Result(response, nil)
	if result == nil {
		out.Partial = false
		if response.Err != nil && response.Payload.SchemaID != "" {
			out.Receipt = int32(pb.SendStatus_SEND_STATUS_REJECTED)
		}
		return out
	}
	out.Target = Target(result.GetTarget())
	out.Receipt = int32(result.GetStatus())
	for _, part := range result.GetPartResults() {
		out.Part(part.GetStatus())
	}
	if result.GetStatus() == pb.SendStatus_SEND_STATUS_PARTIAL {
		out.Partial = true
	}
	if result.GetStatus() == pb.SendStatus_SEND_STATUS_REJECTED {
		out.Partial = false
		if out.Status == Succeeded {
			out.Status = Denied
		}
	}
	return out
}

// Part 累计单个物理操作的已知回执状态。
func (o *Outcome) Part(status pb.PartStatus) {
	switch status {
	case pb.PartStatus_PART_STATUS_ACCEPTED:
		o.Accepted++
	case pb.PartStatus_PART_STATUS_REJECTED:
		o.Rejected++
	case pb.PartStatus_PART_STATUS_UNKNOWN:
		o.Unknown++
	case pb.PartStatus_PART_STATUS_NOT_ATTEMPTED:
		o.NotAttempted++
	}
}
