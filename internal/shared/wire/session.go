package wire

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/shared/tune"
	"google.golang.org/protobuf/proto"
)

// defaultPriorityFrames 限定优先通道（Response/Cancel/控制帧）的容量。
const defaultPriorityFrames = 1024

// Payload 携带一次调用或响应的业务载荷。
type Payload struct {
	Encoding      pb.PayloadEncoding // Bytes 的编码
	SchemaID      string             // 载荷契约 ID；为空表示没有载荷
	SchemaVersion uint32             // 载荷契约版本
	Bytes         []byte             // 编码后的载荷，其长度计入准入预算
}

// Request 描述本端发起的一次调用。
type Request struct {
	Target  string // 被调用的 route/service 或 Core 服务名
	Payload Payload
	TraceID []byte // 16 字节业务追踪 ID；没有业务上下文时为空
	// Deadline 为零时使用 Options.DefaultDeadline；最终期限还会受 ctx 与父调用约束。
	Deadline time.Time
	// ParentCallID 只能由插件侧设置，引用同 Session 中仍在途的 Core→插件 请求。
	ParentCallID uint64
	// Attach 只保存在本端；对端以本调用为父发起子请求时，交给子请求的 Handler（Core 借此派生可信上下文）。
	Attach any
	// RejectOversize 在入队前检查完整请求帧，超限时保留 Session 以便发送原调用的响应。
	RejectOversize bool
	// Late 在本地超时或取消后的首个响应到达时，由读循环在锁外调用；回调须及时返回。
	// 请求尚在队列中时，撤回后在锁外立即以本地结果调用一次；LocalErrorCode 保留本地结束原因。
	// 准入时调用已取消或期限已过同样在锁外立即通知，表示没有实际在途执行。
	Late func(Response)
}

// Response 携带一次调用的结果；Payload 与 Err 可以同时存在（例如部分发送成功）。
type Response struct {
	Payload Payload       // 对端返回的业务结果；出错时也可能携带有效的部分结果
	Err     *pb.ErrorInfo // 对调用者公开的错误；对端发来的未知错误码已映射为 INTERNAL
	// 对端发来的原始错误码，只供内部诊断；与 Err.Code 不同说明发生了映射。
	RawErrorCode pb.ErrorCode
	// LocalErrorCode 仅在 Late 回调中携带先前本地结束的错误码，不上协议帧。
	LocalErrorCode pb.ErrorCode
	// Disconnected 标记实际 Session 断链，区别于目标返回的 UNAVAILABLE。
	Disconnected bool
	// Unobserved 标记请求可能已执行，但没有实际结束响应。
	Unobserved bool
}

// Inbound 描述对端发来的一次调用。
type Inbound struct {
	CallID   uint64 // 对端分配的调用编号
	Target   string // 被调用的 route/service 名
	Payload  Payload
	TraceID  []byte    // 对端帧上的追踪 ID
	Deadline time.Time // 有效期限，已按父调用期限收紧
	// 父调用编号；Admit 看到的是帧上声明的值，Handler 看到的是已校验在途的值，0 表示没有。
	ParentCallID uint64
	// 父调用（本端发起）的 Request.Attach；无父调用时为 nil。
	ParentAttach any
}

// Handler 处理对端调用；ctx 在本端期限到达、对端取消、父调用结束或 Session 关闭时取消。
// 返回值即响应：没有业务结果时必须返回 Err。
type Handler func(ctx context.Context, in *Inbound) Response

// CallError 把对端或本端的 ErrorInfo 包装成 error。
type CallError struct {
	ErrorInfo *pb.ErrorInfo // 调用者可见的错误
}

// Error 返回「错误码: 安全消息」。
func (e *CallError) Error() string {
	return fmt.Sprintf("%s: %s", e.ErrorInfo.GetCode(), e.ErrorInfo.GetSafeMessage())
}

// Code 返回错误码。
func (e *CallError) Code() pb.ErrorCode { return e.ErrorInfo.GetCode() }

// callErr 构造本地产生的调用错误。
func callErr(code pb.ErrorCode, msg string) *CallError {
	return &CallError{ErrorInfo: &pb.ErrorInfo{Code: code, SafeMessage: msg}}
}

// CodeOf 返回 err 中的协议错误码；不是 *CallError 时返回 UNSPECIFIED。
func CodeOf(err error) pb.ErrorCode {
	var ce *CallError
	if errors.As(err, &ce) {
		return ce.Code()
	}
	return pb.ErrorCode_ERROR_CODE_UNSPECIFIED
}

// Options 配置一个 Session。
type Options struct {
	Local         pb.InitiatorSide // 本端身份（CORE 或 PLUGIN）
	SessionID     []byte           // 握手分配的 16 字节 Session ID
	ProtocolMinor uint32           // 协商出的协议次版本，写入发出的帧并核对收到的帧
	// 插件的认证 ID：Local 为 PLUGIN 时写入发出的帧，Local 为 CORE 时用来核对对端帧。
	SourcePluginID string
	// Handler 处理对端的业务 REQUEST；为 nil 时回复 UNSUPPORTED。
	Handler Handler
	// Control 在读循环中同步处理非调用帧（控制帧与 EVENT），保证状态变化按帧顺序生效；返回错误关闭 Session。
	Control func(*pb.Envelope) error
	// Event 在读循环中接纳 EVENT，必须立即返回；处理结束后调用 release 归还载荷预算。
	// 为 nil 时 EVENT 交给 Control；release 可重复调用。
	Event func(env *pb.Envelope, release func())
	// Admit 在读循环中同步决定是否接受对端的业务 REQUEST（阶段门禁）；返回非 nil 时直接回该错误，不执行 Handler。
	// 必须在读循环中同步判断：状态变化（如 ACTIVATED）也在读循环中同步生效，帧顺序因此得到保证。
	Admit func(*Inbound) *pb.ErrorInfo
	// ObserveRejected 记录已认证业务请求的准入终态，在 Session 锁外执行。
	ObserveRejected func(context.Context, *Inbound, string, pb.ErrorCode)
	// RequestActivity 在阶段准入后同步取得请求活动，和调用方的停止门禁互斥。
	// 返回的释放函数在预算拒绝或 Handler 结束时调用；回调持有 Session 锁，须立即返回且避免回读 Session。
	RequestActivity func(*Inbound) (release func(), err *pb.ErrorInfo)
	Global          *Budget // 跨 Session 共享的全局预算；为 nil 时不限额（插件侧）

	// 以下可调值为零时使用 tune.Defaults()；正常运行由 Core 与 SDK 显式设置。

	// MaxInflight 限定每方向在途业务请求数。
	MaxInflight int
	// MaxBytes 限定每方向在途与排队载荷字节数。
	MaxBytes int64
	// PriorityFrames 覆盖优先通道容量。
	PriorityFrames int
	// DefaultDeadline 覆盖默认请求期限。
	DefaultDeadline time.Duration
}

// Stats 汇总 Session 的可观测计数。
type Stats struct {
	LateResponses  int64 // 迟到、重复或未知的 Response 数
	UnknownCancels int64 // 找不到对应在途调用的 Cancel 数
	DroppedEvents  int64 // 接收方向预算不足而丢弃的 EVENT 数
}

// callState 表示本端业务帧在写出方向上的进度，只前进不回退。
type callState int

// 请求的写出状态。
const (
	queued    callState = iota // 在业务队列中等待 writer
	writing                    // writer 正在写出
	written                    // 已完整写出
	withdrawn                  // 写出前被结束，已移出队列，永不上线
)

// outCall 跟踪本端发起的 REQUEST 或 EVENT；EVENT 只等待写出结果。
type outCall struct {
	id uint64 // 本端分配的调用编号
	// 待写出的业务帧，由 Session.mu 保护；移出队列或写出后置 nil，不再持有载荷。
	env      *pb.Envelope
	deadline time.Time // 有效期限，子调用不能超过它
	// Request.Attach，交给以本调用为父的子请求的 Handler。
	attach any
	trace  CallTrace
	late   func(Response) // Request.Late，本地超时或取消后保留到首个响应或 Session 关闭
	// result 容量 1，只写一次。
	result chan Response
	// eventResult 非 nil 表示无业务回执的 EVENT；只通知写出结果，不登记到 pending。
	eventResult chan error
	eventDone   func() // EVENT 撤回或实际写出结束后调用；始终在 Session.mu 外执行。

	// ctx 在调用存续期间有效，结束时取消（子调用以此派生）。
	ctx context.Context
	// cancel 取消 ctx。
	cancel context.CancelFunc

	// 以下字段由 Session.mu 保护。

	bytes int64 // 仍计入本方向与全局预算的载荷字节；归还后为 0，保证只归还一次
	state callState
	// finished 为 true 表示调用方已得到结果；REQUEST 同时移出 pending。
	finished bool
	// 写出过程中被本端放弃时，写完后发送 Cancel 的原因；UNSPECIFIED 表示不发。
	cancelReason pb.CancelReason
}

// priorityFrame 承载优先通道中的一帧；written 非 nil 时在写出完成后收到写结果。
type priorityFrame struct {
	env *pb.Envelope
	// written 为 nil 时不通知写结果；否则容量 1，收到一次写结果。
	written chan error
	// closeAfterWrite 保留响应写出后关闭 Session 的原因。
	closeAfterWrite error
}

type inboundResponseKey struct{}

type inboundResponse struct {
	session *Session
	callID  uint64
}

// inCall 跟踪对端发起、尚未响应的一次调用。
type inCall struct {
	bytes    int64     // 请求载荷字节数，响应时归还
	deadline time.Time // 有效期限，用于约束本端发起的子请求
	// cancel 取消 Handler 的 ctx（对端 Cancel 或 Session 关闭时）。
	cancel context.CancelFunc
	// closeAfterWrite 由 Handler 登记，在同一响应帧发出后关闭 Session；受 Session.mu 保护。
	closeAfterWrite error
}

// Session 在一条已认证连接上收发双向调用。
type Session struct {
	conn *Conn
	opt  Options          // 已补齐默认值的配置，创建后不变
	peer pb.InitiatorSide // 对端身份，由 opt.Local 推出

	// 优先通道：Response、Cancel 与控制帧，先于业务 REQUEST/EVENT 写出。
	priority chan priorityFrame
	// bizSig 容量 1，有新业务帧入队时唤醒 writer。
	bizSig chan struct{}
	// done 在 Session 关闭时关闭。
	done chan struct{}

	// mu 保护以下字段以及各 outCall 中标明由它保护的字段。
	mu     sync.Mutex
	nextID uint64 // 本端最近分配的调用编号
	lastIn uint64 // 对端最近的调用编号，用于检查单调递增
	// 等待写出的业务帧，按入队顺序排列，只含 queued 状态的发送。
	biz           []*outCall
	events        map[*outCall]struct{}     // 尚未写完的 EVENT，由 mu 保护
	pending       map[uint64]*outCall       // 本端发起、尚未完成的调用
	lateCallbacks map[uint64]func(Response) // 本地超时或取消后仍等待实际响应的调用；不占业务准入
	inbound       map[uint64]*inCall        // 对端发起、尚未响应的调用
	outBytes      int64                     // 本方向仍计入预算的载荷字节
	inBytes       int64                     // 对端方向在途的载荷字节
	err           error                     // 关闭原因；非 nil 表示 Session 已关闭
	// changed 在在途调用数变化时关闭并替换，唤醒 WaitIdle。
	changed chan struct{}

	// late 计数迟到、重复或未知的 Response。
	late atomic.Int64
	// unknownCancel 计数找不到在途调用的 Cancel。
	unknownCancel atomic.Int64
	droppedEvents atomic.Int64
	// closeOnce 保证关闭流程只执行一次。
	closeOnce sync.Once
}

// NewSession 在已认证的连接上创建 Session 并立即启动读写循环。
func NewSession(conn *Conn, opt Options) *Session {
	s := New(conn, opt)
	s.Start()
	return s
}

// New 创建 Session 但不启动读写循环；回调需要引用该 Session 时，先保存指针再调用 Start，
// 避免第一帧在赋值之前就被处理。
func New(conn *Conn, opt Options) *Session {
	defaults := tune.Defaults()
	if opt.MaxInflight == 0 {
		opt.MaxInflight = defaults.SessionMaxInflight
	}
	if opt.MaxBytes == 0 {
		opt.MaxBytes = defaults.SessionMaxPayload
	}
	if opt.PriorityFrames == 0 {
		opt.PriorityFrames = defaultPriorityFrames
	}
	if opt.DefaultDeadline == 0 {
		opt.DefaultDeadline = defaults.RequestTimeout
	}

	peer := pb.InitiatorSide_INITIATOR_SIDE_CORE
	if opt.Local == pb.InitiatorSide_INITIATOR_SIDE_CORE {
		peer = pb.InitiatorSide_INITIATOR_SIDE_PLUGIN
	}

	s := &Session{
		conn: conn, opt: opt, peer: peer,
		priority: make(chan priorityFrame, opt.PriorityFrames),
		bizSig:   make(chan struct{}, 1),
		done:     make(chan struct{}),
		pending:  map[uint64]*outCall{},
		events:   map[*outCall]struct{}{},
		inbound:  map[uint64]*inCall{},
		changed:  make(chan struct{}),
	}
	return s
}

// Start 启动读循环与写循环；只能调用一次。
func (s *Session) Start() {
	go s.readLoop()
	go s.writeLoop()
}

// Done 在 Session 关闭后关闭。
func (s *Session) Done() <-chan struct{} { return s.done }

// Err 返回 Session 关闭的原因（未关闭时为 nil）。
func (s *Session) Err() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.err
}

// Close 主动关闭 Session；未完成的调用以 UNAVAILABLE 结束。
func (s *Session) Close() error {
	s.fail(errors.New("session is closed"))
	return nil
}

// CloseAfterResponse 在 ctx 对应本 Session 的在途请求时，待其响应写出后以 cause 关闭；其他请求直接关闭。
func (s *Session) CloseAfterResponse(ctx context.Context, cause error) {
	response, _ := ctx.Value(inboundResponseKey{}).(inboundResponse)
	if response.session == s {
		s.mu.Lock()
		call := s.inbound[response.callID]
		if call != nil {
			call.closeAfterWrite = cause
			s.mu.Unlock()
			return
		}
		s.mu.Unlock()
	}

	s.fail(cause)
}

// Stats 返回计数快照。
func (s *Session) Stats() Stats {
	return Stats{LateResponses: s.late.Load(), UnknownCancels: s.unknownCancel.Load(), DroppedEvents: s.droppedEvents.Load()}
}

// envelope 构造本 Session 发出的帧外壳：协议版本、session_id，插件侧另填 source_plugin_id。
func (s *Session) envelope(kind pb.FrameKind) *pb.Envelope {
	env := &pb.Envelope{
		ProtocolMajor: validate.ProtocolMajor, ProtocolMinor: s.opt.ProtocolMinor,
		SessionId: s.opt.SessionID, Kind: kind,
	}
	if s.opt.Local == pb.InitiatorSide_INITIATOR_SIDE_PLUGIN {
		env.SourcePluginId = s.opt.SourcePluginID
	}
	return env
}

// setPayload 把业务载荷写入帧。
func setPayload(env *pb.Envelope, p Payload) {
	env.PayloadEncoding, env.SchemaId, env.SchemaVersion, env.Payload = p.Encoding, p.SchemaID, p.SchemaVersion, p.Bytes
}

// ControlEnvelope 构造控制帧（以及 Core 固定载荷）的 Envelope：PROTOBUF 编码、确定性序列化、
// schema_id 为 alonabot.<snake>.v1。sourcePluginID 只在插件发出的帧上设置。Core、SDK 与 Session 共用。
func ControlEnvelope(sid []byte, minor uint32, sourcePluginID string, kind pb.FrameKind, msg proto.Message) (*pb.Envelope, error) {
	data, err := proto.MarshalOptions{Deterministic: true}.Marshal(msg)
	if err != nil {
		return nil, err
	}
	return &pb.Envelope{ProtocolMajor: validate.ProtocolMajor, ProtocolMinor: minor, SessionId: sid, Kind: kind,
		SourcePluginId: sourcePluginID, PayloadEncoding: pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF,
		SchemaId: validate.SchemaID(msg), SchemaVersion: validate.SchemaVersion, Payload: data}, nil
}

// controlEnvelope 以本 Session 的身份与协商版本构造控制帧。
func (s *Session) controlEnvelope(kind pb.FrameKind, msg proto.Message) (*pb.Envelope, error) {
	src := ""
	if s.opt.Local == pb.InitiatorSide_INITIATOR_SIDE_PLUGIN {
		src = s.opt.SourcePluginID
	}
	return ControlEnvelope(s.opt.SessionID, s.opt.ProtocolMinor, src, kind, msg)
}

// SendControl 经优先通道发出控制帧。
func (s *Session) SendControl(kind pb.FrameKind, msg proto.Message) error {
	env, err := s.controlEnvelope(kind, msg)
	if err != nil {
		return err
	}
	return s.enqueuePriority(env)
}

// SendControlSync 发出控制帧并等待唯一 writer 把它完整写出（例如 ACTIVATED 写完后才打开 ready gate）。
func (s *Session) SendControlSync(kind pb.FrameKind, msg proto.Message) error {
	env, err := s.controlEnvelope(kind, msg)
	if err != nil {
		return err
	}
	return s.SendEnvelopeSync(env)
}

// SendEnvelopeSync 经优先通道发出调用方构造好的控制帧（例如带 ErrorInfo 的 SESSION_ERROR）并等待写出。
func (s *Session) SendEnvelopeSync(env *pb.Envelope) error {
	written := make(chan error, 1)
	if err := s.enqueuePriorityFrame(priorityFrame{env: env, written: written}); err != nil {
		return err
	}
	select {
	case err := <-written:
		return err
	case <-s.done:
		return callErr(pb.ErrorCode_ERROR_CODE_UNAVAILABLE, "session is closed; the control frame may not have been written")
	}
}

// enqueuePriority 把帧放入有界优先通道；放不进说明连控制通道都无法推进，关闭 Session。
func (s *Session) enqueuePriority(env *pb.Envelope) error {
	return s.enqueuePriorityFrame(priorityFrame{env: env})
}

// enqueuePriorityFrame 把一帧放入优先通道，可携带写结果通知。
func (s *Session) enqueuePriorityFrame(f priorityFrame) error {
	select {
	case <-s.done:
		return callErr(pb.ErrorCode_ERROR_CODE_UNAVAILABLE, "session is closed")
	default:
	}
	select {
	case s.priority <- f:
		return nil
	default:
		err := errors.New("priority channel is full; control frames and responses cannot proceed")
		s.fail(err)
		return callErr(pb.ErrorCode_ERROR_CODE_UNAVAILABLE, err.Error())
	}
}

// Call 发起一次调用并等待结果。准入不足时立即返回 RESOURCE_EXHAUSTED，入队前观察到取消时不分配请求编号。
// RejectOversize 在入队前拒绝超帧请求。本地期限或取消先结束调用并返回，再尽力通知对端。
// 已发出的副作用不会撤销，也不自动重试。
func (s *Session) Call(ctx context.Context, req Request) (result Response, failure error) {
	if trace := CallTraceFrom(ctx); trace != nil {
		defer func() { trace.ObserveResponse(req.Target, result) }()
	}
	independentTrace := len(req.TraceID) == 0 && req.ParentCallID == 0 && s.opt.Local == pb.InitiatorSide_INITIATOR_SIDE_PLUGIN && IndependentBusiness(req.Target)
	if independentTrace {
		req.TraceID = make([]byte, validate.TraceIDLen)
		rand.Read(req.TraceID)
	} else if len(req.TraceID) == 0 {
		req.TraceID = TraceBytes(ctx)
	}

	// 1. 有效期限取请求期限（或默认期限）与 ctx 期限中较早者。
	n := int64(len(req.Payload.Bytes))
	deadline := req.Deadline
	if deadline.IsZero() {
		deadline = time.Now().Add(s.opt.DefaultDeadline)
	}
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}

	// 2. 在 s.mu 下做准入：Session 未关闭、本方向未满、父调用在途（子请求不延长父期限）、期限未过、全局预算可占用。
	s.mu.Lock()
	if s.err != nil {
		s.mu.Unlock()
		return Response{}, callErr(pb.ErrorCode_ERROR_CODE_UNAVAILABLE, "session is closed")
	}
	if len(s.pending) >= s.opt.MaxInflight || s.outBytes+n > s.opt.MaxBytes {
		s.mu.Unlock()
		return Response{}, callErr(pb.ErrorCode_ERROR_CODE_RESOURCE_EXHAUSTED, "in-flight request count or byte budget for this direction is full")
	}
	var parent *inCall
	if req.ParentCallID != 0 {
		parent = s.inbound[req.ParentCallID]
		if s.opt.Local != pb.InitiatorSide_INITIATOR_SIDE_PLUGIN || parent == nil {
			s.mu.Unlock()
			return Response{}, callErr(pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, "parent call does not exist or has finished")
		}
		if parent.deadline.Before(deadline) {
			deadline = parent.deadline // 子请求不得延长父期限
		}
	}
	if !deadline.After(time.Now()) {
		s.mu.Unlock()
		return rejectUnsentCall(req, pb.ErrorCode_ERROR_CODE_DEADLINE_EXCEEDED, "deadline already passed; request not sent")
	}
	if !s.opt.Global.Acquire(n) {
		s.mu.Unlock()
		return Response{}, callErr(pb.ErrorCode_ERROR_CODE_RESOURCE_EXHAUSTED, "Core global payload budget is full")
	}

	// 3. 入队前检查取消与约定的完整帧大小，拒绝时归还预算，不占用请求编号。
	if err := ctx.Err(); err != nil {
		s.opt.Global.Release(n)
		s.mu.Unlock()
		code := pb.ErrorCode_ERROR_CODE_CANCELLED
		if err == context.DeadlineExceeded {
			code = pb.ErrorCode_ERROR_CODE_DEADLINE_EXCEEDED
		}
		return rejectUnsentCall(req, code, err.Error())
	}

	id := s.nextID + 1
	env := s.envelope(pb.FrameKind_FRAME_KIND_REQUEST)
	env.InitiatorSide, env.CallId, env.Target, env.TraceId = s.opt.Local, id, req.Target, req.TraceID
	env.DeadlineUnixMs = proto.Int64(deadline.UnixMilli())
	if req.ParentCallID != 0 {
		env.ParentCallId = proto.Uint64(req.ParentCallID)
	}
	setPayload(env, req.Payload)
	if independentTrace && proto.Size(env) > MaxFrame {
		env.TraceId = nil
	}
	if req.RejectOversize {
		if size := proto.Size(env); size > MaxFrame {
			s.opt.Global.Release(n)
			s.mu.Unlock()
			return Response{}, fmt.Errorf("%w: %d bytes", ErrFrameTooLarge, size)
		}
	}

	s.nextID = id
	cctx, cancel := context.WithCancel(WithTraceID(context.Background(), req.TraceID))
	c := &outCall{id: id, env: env, bytes: n, deadline: deadline, attach: req.Attach, late: req.Late, result: make(chan Response, 1), ctx: cctx, cancel: cancel}
	if trace := CallTraceFrom(ctx); trace != nil && s.opt.Local == pb.InitiatorSide_INITIATOR_SIDE_CORE {
		trace.BindCall(s.opt.SessionID, id)
		if req.Attach != nil {
			c.trace = trace
		}
	}
	s.pending[id] = c
	s.outBytes += n
	s.biz = append(s.biz, c)
	s.mu.Unlock()
	s.signalBiz()

	// 4. 等待结果；本地期限或 ctx 先到时放弃调用（见 abandon）。
	timer := time.NewTimer(time.Until(deadline))
	defer timer.Stop()
	select {
	case r := <-c.result:
		return r, errorOf(r)
	case <-timer.C:
		return s.abandon(c, pb.ErrorCode_ERROR_CODE_DEADLINE_EXCEEDED, pb.CancelReason_CANCEL_REASON_DEADLINE_EXCEEDED, "call exceeded its deadline")
	case <-ctx.Done():
		code := pb.ErrorCode_ERROR_CODE_CANCELLED
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			code = pb.ErrorCode_ERROR_CODE_DEADLINE_EXCEEDED
		}
		return s.abandon(c, code, pb.CancelReason_CANCEL_REASON_CALLER_CANCELLED, "caller cancelled")
	}
}

// rejectUnsentCall 返回未入队请求的结束原因，并在 Session 锁外通知 Late 释放本次活动。
func rejectUnsentCall(req Request, code pb.ErrorCode, message string) (Response, error) {
	err := callErr(code, message)
	if req.Late != nil {
		req.Late(Response{Err: err.ErrorInfo, LocalErrorCode: code})
	}
	return Response{}, err
}

type eventCompletionKey struct{}

type eventCompletion struct {
	parent  *eventCompletion
	claimed bool // 只由同步调用 SendEvent 的 goroutine 读写。
	finish  func()
}

// TrackEvent 在内部调用链上登记帧完成通知；返回函数处理未交接给 Session 的同步实现。
// Session 接管后，取消只结束调用方等待，通知延后至帧撤回或实际写出结束。
func TrackEvent(ctx context.Context, done func()) (context.Context, func()) {
	parent, _ := ctx.Value(eventCompletionKey{}).(*eventCompletion)
	c := &eventCompletion{parent: parent, finish: sync.OnceFunc(done)}
	return context.WithValue(ctx, eventCompletionKey{}, c), func() {
		if !c.claimed {
			c.finish()
		}
	}
}

// claimEvent 接管当前事件及祖先的完成回调，返回可在写出或撤回时调用的完成函数。
func claimEvent(ctx context.Context) func() {
	c, _ := ctx.Value(eventCompletionKey{}).(*eventCompletion)
	for next := c; next != nil; next = next.parent {
		next.claimed = true
	}
	return func() {
		for next := c; next != nil; next = next.parent {
			next.finish()
		}
	}
}

// SendEvent 在 Core 侧发送 EVENT，等待帧写出；事件与 REQUEST 共用业务 FIFO 和载荷预算。
// ctx 在写出前结束时撤回帧；写出中结束时先返回，预算保留到 writer 完成。
func (s *Session) SendEvent(ctx context.Context, target string, ev *pb.BusEvent) error {
	complete := claimEvent(ctx)
	accepted := false
	defer func() {
		if !accepted {
			complete()
		}
	}()
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.opt.Local != pb.InitiatorSide_INITIATOR_SIDE_CORE {
		return callErr(pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, "only Core can send events")
	}
	env, err := s.controlEnvelope(pb.FrameKind_FRAME_KIND_EVENT, ev)
	if err != nil {
		return fmt.Errorf("encode BusEvent: %w", err)
	}
	env.Target = target
	n := int64(len(env.Payload))

	// 1. 事件只占字节预算，不占在途 Request 条数。
	s.mu.Lock()
	if s.err != nil {
		s.mu.Unlock()
		return callErr(pb.ErrorCode_ERROR_CODE_UNAVAILABLE, "session is closed")
	}
	if s.outBytes+n > s.opt.MaxBytes || !s.opt.Global.Acquire(n) {
		s.mu.Unlock()
		return callErr(pb.ErrorCode_ERROR_CODE_RESOURCE_EXHAUSTED, "event payload budget is full")
	}
	c := &outCall{env: env, bytes: n, eventResult: make(chan error, 1), eventDone: complete}
	s.events[c] = struct{}{}
	s.outBytes += n
	s.biz = append(s.biz, c)
	accepted = true
	s.mu.Unlock()
	s.signalBiz()

	// 2. 只等唯一 writer 的结果；取消通知不产生 CANCEL 帧。
	select {
	case err := <-c.eventResult:
		return err
	case <-ctx.Done():
		s.finishEvent(c, ctx.Err())
		return <-c.eventResult
	}
}

// finishEvent 交付事件等待结果；仍在队列时撤回帧并归还预算，写出中的帧由 writer 收尾。
func (s *Session) finishEvent(c *outCall, err error) {
	s.mu.Lock()
	if c.finished {
		s.mu.Unlock()
		return
	}
	c.finished = true
	var done func()
	if c.state == queued {
		s.unqueueLocked(c)
		c.state = withdrawn
		s.releaseLocked(c)
		delete(s.events, c)
		done, c.eventDone = c.eventDone, nil
	}
	s.mu.Unlock()
	if done != nil {
		done()
	}
	c.eventResult <- err // 容量为 1，结果仅由第一个结束者交付。
}

// writeEvent 写出事件帧并释放在途预算，仅在等待者尚未结束时交付写入结果。
func (s *Session) writeEvent(c *outCall, env *pb.Envelope) {
	err := s.write(env)
	s.mu.Lock()
	c.state, c.env = written, nil
	s.releaseLocked(c)
	delete(s.events, c)
	notify := !c.finished
	c.finished = true
	done := c.eventDone
	c.eventDone = nil
	s.mu.Unlock()
	if done != nil {
		done()
	}
	if notify {
		c.eventResult <- err
	}
}

// receiveEvent 在读循环中只占预算并交接，业务处理和释放由 Event 回调负责。
func (s *Session) receiveEvent(env *pb.Envelope) {
	n := int64(len(env.Payload))
	s.mu.Lock()
	if s.inBytes+n > s.opt.MaxBytes || !s.opt.Global.Acquire(n) {
		s.mu.Unlock()
		s.droppedEvents.Add(1)
		return
	}
	s.inBytes += n
	s.mu.Unlock()
	var once sync.Once // 重复 release 只归还一次预算。
	s.opt.Event(env, func() {
		once.Do(func() {
			s.mu.Lock()
			s.inBytes -= n
			s.mu.Unlock()
			s.opt.Global.Release(n)
		})
	})
}

// errorOf 把结果中的错误转为 *CallError；没有错误时返回 nil。
func errorOf(r Response) error {
	if r.Err != nil {
		return &CallError{ErrorInfo: r.Err}
	}
	return nil
}

// abandon 在本地先结束调用，再按写出状态撤回请求或随后发送 Cancel（见 complete）。
func (s *Session) abandon(c *outCall, code pb.ErrorCode, reason pb.CancelReason, msg string) (Response, error) {
	s.complete(c, Response{Err: &pb.ErrorInfo{Code: code, SafeMessage: msg}}, reason)
	r := <-c.result // 本地结束的结果，或先一步到达的真实结果
	return r, errorOf(r)
}

// CancelOutbound 结束本端所有在途请求（停止时 drain 到期后使用）：调用者得到 CANCELLED，对端按写出状态收到 Cancel。
func (s *Session) CancelOutbound(reason pb.CancelReason) {
	s.mu.Lock()
	calls := make([]*outCall, 0, len(s.pending))
	for _, c := range s.pending {
		calls = append(calls, c)
	}
	s.mu.Unlock()
	for _, c := range calls {
		s.complete(c, Response{Err: &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_CANCELLED, SafeMessage: "plugin is stopping"}}, reason)
	}
}

// Inflight 返回在途的本端请求数与对端请求数。
func (s *Session) Inflight() (outbound, inbound int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.pending), len(s.inbound)
}

// WaitIdle 等待两个方向都没有在途调用；ctx 结束时返回其错误，Session 关闭时返回 nil。
func (s *Session) WaitIdle(ctx context.Context) error {
	for {
		s.mu.Lock()
		if len(s.pending) == 0 && len(s.inbound) == 0 {
			s.mu.Unlock()
			return nil
		}
		ch := s.changed
		s.mu.Unlock()
		select {
		case <-ch:
		case <-s.done:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// notifyChange 唤醒 WaitIdle；调用方必须持有 s.mu。
func (s *Session) notifyChange() {
	close(s.changed)
	s.changed = make(chan struct{})
}

// sendCancel 经优先通道发出本端调用 id 的 Cancel；只能在该 Request 已完整写出后调用。
func (s *Session) sendCancel(id uint64, reason pb.CancelReason) {
	env, err := s.controlEnvelope(pb.FrameKind_FRAME_KIND_CANCEL, &pb.Cancel{Reason: reason})
	if err != nil {
		return
	}
	env.InitiatorSide, env.CallId = s.opt.Local, id
	_ = s.enqueuePriority(env)
}

// complete 只完成一次调用：移出在途表、取消其 ctx（连带取消以它为父的子调用）并交付结果。
// reason 非 UNSPECIFIED 表示本端放弃调用，按写出状态处理线上请求：尚未写出则移出队列、永不上线，
// 正在写出则写完后再发 Cancel，已写出则立即发 Cancel（Cancel 不会越过自己的 Request）。
// 预算在调用结束且 writer 不再持有载荷时归还：正在写出的载荷由 writeRequest 写完后归还。
func (s *Session) complete(c *outCall, r Response, reason pb.CancelReason) bool {
	// 1. 在 s.mu 下结束调用，并按写出状态决定载荷与预算的去向。
	s.mu.Lock()
	if c.finished {
		s.mu.Unlock()
		return false
	}
	c.finished = true
	r.Unobserved = c.state != queued && (r.Disconnected || reason != pb.CancelReason_CANCEL_REASON_UNSPECIFIED)
	delete(s.pending, c.id)
	// 本地结束后实际执行仍可能返回；只保留回调，载荷与准入按原流程释放。
	var late func(Response)
	if reason != pb.CancelReason_CANCEL_REASON_UNSPECIFIED && c.late != nil && s.err == nil {
		localCode := r.Err.GetCode()
		notify := func(response Response) {
			response.LocalErrorCode = localCode
			c.late(response)
		}
		if c.state == queued {
			late = notify // 请求将被撤回，实际响应永远不会到达。
		} else {
			if s.lateCallbacks == nil {
				s.lateCallbacks = make(map[uint64]func(Response))
			}
			s.lateCallbacks[c.id] = notify
		}
	}
	s.notifyChange()
	sendCancel := false
	switch c.state {
	case queued:
		s.unqueueLocked(c)
		c.state = withdrawn
		s.releaseLocked(c)
	case writing:
		c.cancelReason = reason
	case written:
		s.releaseLocked(c)
		sendCancel = reason != pb.CancelReason_CANCEL_REASON_UNSPECIFIED
	}
	s.mu.Unlock()

	// 2. 交付结果后再通知对端，调用者不等待 Cancel 入队。
	c.cancel()
	c.result <- r
	if late != nil {
		late(r)
	}
	if sendCancel {
		s.sendCancel(c.id, reason)
	}
	return true
}

// unqueueLocked 把尚未写出的调用移出业务队列并丢弃其帧；调用方持有 s.mu。
func (s *Session) unqueueLocked(c *outCall) {
	for i, q := range s.biz {
		if q == c {
			copy(s.biz[i:], s.biz[i+1:])
			s.biz[len(s.biz)-1] = nil
			s.biz = s.biz[:len(s.biz)-1]
			break
		}
	}
	c.env = nil
}

// releaseLocked 归还调用占用的本方向与全局预算，重复调用无副作用；调用方持有 s.mu。
func (s *Session) releaseLocked(c *outCall) {
	s.outBytes -= c.bytes
	s.opt.Global.Release(c.bytes)
	c.bytes = 0
}

// signalBiz 唤醒 writer 处理业务队列；已有未处理的信号时不阻塞。
func (s *Session) signalBiz() {
	select {
	case s.bizSig <- struct{}{}:
	default:
	}
}

// popBiz 取出队首 REQUEST 或 EVENT 并标记为正在写出；队列中只有尚未结束的发送。
func (s *Session) popBiz() (*outCall, *pb.Envelope) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.biz) == 0 {
		return nil, nil
	}
	c := s.biz[0]
	s.biz[0] = nil
	s.biz = s.biz[1:]
	c.state = writing
	return c, c.env
}

// writeLoop 作为唯一的写者运行：优先通道（Response/Cancel/控制）先于业务 REQUEST/EVENT 写出。
func (s *Session) writeLoop() {
	for {
		select {
		case f := <-s.priority:
			s.writePriority(f)
			continue
		case <-s.done:
			return
		default:
		}
		if c, env := s.popBiz(); c != nil {
			if c.eventResult != nil {
				s.writeEvent(c, env)
			} else {
				s.writeRequest(c, env)
			}
			continue
		}
		select {
		case f := <-s.priority:
			s.writePriority(f)
		case <-s.bizSig:
		case <-s.done:
			return
		}
	}
}

// write 写出一帧；失败时关闭 Session。
func (s *Session) write(env *pb.Envelope) error {
	err := s.conn.WriteFrame(env)
	if err != nil {
		s.fail(fmt.Errorf("write frame: %w", err))
	}
	return err
}

// writePriority 写出优先通道的一帧，再通知写结果或执行已登记的关闭。
func (s *Session) writePriority(f priorityFrame) {
	err := s.write(f.env)
	if f.written != nil {
		f.written <- err
	}
	if err == nil && f.closeAfterWrite != nil {
		s.fail(f.closeAfterWrite)
	}
}

// writeRequest 写出一个 REQUEST；写出期间调用已结束时，写完才归还预算并按需发送 Cancel。
func (s *Session) writeRequest(c *outCall, env *pb.Envelope) {
	_ = s.write(env) // 写失败会关闭 Session，由 fail 结束调用
	s.mu.Lock()
	c.state, c.env = written, nil
	reason := pb.CancelReason_CANCEL_REASON_UNSPECIFIED
	if c.finished {
		s.releaseLocked(c)
		reason = c.cancelReason
	}
	s.mu.Unlock()
	if reason != pb.CancelReason_CANCEL_REASON_UNSPECIFIED {
		s.sendCancel(c.id, reason)
	}
}

// readLoop 作为唯一的读者运行：调用帧与 Handler 执行分离，控制帧同步交给 Options.Control。
func (s *Session) readLoop() {
	for {
		env, err := s.conn.ReadFrame()
		if err != nil {
			s.fail(fmt.Errorf("read frame: %w", err))
			return
		}
		if err := s.dispatch(env); err != nil {
			s.fail(err)
			return
		}
	}
}

// dispatch 校验一帧并按种类分流；返回错误时读循环关闭 Session。
func (s *Session) dispatch(env *pb.Envelope) error {
	// 1. 校验帧结构与对端身份。可回复的请求载荷错误留给请求处理，身份仍须通过校验。
	var payloadError *validate.Error
	if err := validate.Envelope(env); err != nil {
		if env.GetKind() != pb.FrameKind_FRAME_KIND_REQUEST || !errors.As(err, &payloadError) || payloadError.Code != pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT {
			return err
		}
	}

	peerID := "" // 对端为 Core 时帧上不带插件来源
	if s.opt.Local == pb.InitiatorSide_INITIATOR_SIDE_CORE {
		peerID = s.opt.SourcePluginID
	}
	if err := CheckPeer(env, s.opt.SessionID, s.opt.ProtocolMinor, peerID); err != nil {
		return err
	}

	// 2. 将已校验的帧交给对应处理函数，其余帧走可选的控制回调。
	switch env.GetKind() {
	case pb.FrameKind_FRAME_KIND_REQUEST:
		return s.onRequest(env, payloadError)
	case pb.FrameKind_FRAME_KIND_RESPONSE:
		return s.onResponse(env)
	case pb.FrameKind_FRAME_KIND_CANCEL:
		return s.onCancel(env)
	case pb.FrameKind_FRAME_KIND_EVENT:
		if s.opt.Event != nil {
			s.receiveEvent(env)
			return nil
		}
	}

	if s.opt.Control == nil {
		return fmt.Errorf("unhandled frame kind %s", env.GetKind())
	}
	return s.opt.Control(env)
}

// payloadOf 从帧中取出业务载荷。
func payloadOf(env *pb.Envelope) Payload {
	return Payload{env.GetPayloadEncoding(), env.GetSchemaId(), env.GetSchemaVersion(), env.GetPayload()}
}

// onRequest 处理对端 REQUEST：检查编号单调、阶段门禁、父调用与准入预算，通过后另起 goroutine 执行 Handler；
// 拒绝时经优先通道回复错误。
func (s *Session) onRequest(env *pb.Envelope, payloadError *validate.Error) error {
	if env.GetInitiatorSide() != s.peer {
		return errors.New("REQUEST initiator_side is not the peer")
	}
	id := env.GetCallId()
	n := int64(len(env.GetPayload()))
	deadline := time.UnixMilli(env.GetDeadlineUnixMs())
	// ParentCallID 先填入帧中声明的值，供 Admit 判断；父调用是否真在途由下面的查找校验。
	in := &Inbound{CallID: id, Target: env.GetTarget(), Payload: payloadOf(env), TraceID: env.GetTraceId(), Deadline: deadline,
		ParentCallID: env.GetParentCallId()}

	// 1. call_id 必须单调递增。
	s.mu.Lock()
	if id <= s.lastIn {
		s.mu.Unlock()
		return fmt.Errorf("peer call_id %d is not increasing (previous %d)", id, s.lastIn)
	}
	s.lastIn = id
	s.mu.Unlock()

	// 2. 阶段门禁；不持锁调用 Admit：回调可以安全地读取调用方自己的状态。
	if s.opt.Admit != nil {
		if e := s.opt.Admit(in); e != nil {
			s.mu.Lock()
			return s.rejectRequest(in, "session_admission", e.GetCode(), e.GetSafeMessage(), nil)
		}
	}

	// 3. 父调用必须是本端仍在途的请求，子请求继承其 ctx 且不延长其期限。
	s.mu.Lock()
	parentCtx := context.Background()
	var parentTrace CallTrace
	if pid := env.GetParentCallId(); env.ParentCallId != nil {
		parent := s.pending[pid]
		if parent == nil {
			return s.rejectRequest(in, "parent_expired", pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, "parent call does not exist or has finished", nil)
		}
		in.ParentCallID, in.ParentAttach, parentCtx, parentTrace = pid, parent.attach, parent.ctx, parent.trace
		if parent.deadline.Before(deadline) {
			deadline = parent.deadline // 子请求不得延长父期限
			in.Deadline = deadline
		}
	}
	// JSON 语法错误只拒绝本次调用；身份、编号、阶段和父调用检查仍先执行。
	if payloadError != nil {
		return s.rejectRequest(in, "request_payload", payloadError.Code, payloadError.Message, nil)
	}
	// 活动登记与在途插入共用 s.mu；正常停止的 WaitIdle 覆盖整个准入区间。
	var release func()
	if s.opt.RequestActivity != nil {
		var err *pb.ErrorInfo
		release, err = s.opt.RequestActivity(in)
		if err != nil {
			return s.rejectRequest(in, "request_activity", err.GetCode(), err.GetSafeMessage(), nil)
		}
	}

	// 4. 对端方向的准入预算；通过后登记在途，另起 goroutine 执行 Handler，读循环不等待它。
	if len(s.inbound) >= s.opt.MaxInflight || s.inBytes+n > s.opt.MaxBytes || !s.opt.Global.Acquire(n) {
		return s.rejectRequest(in, "request_budget", pb.ErrorCode_ERROR_CODE_RESOURCE_EXHAUSTED, "in-flight request count or byte budget for this direction is full", release)
	}
	var releaseTrace func()
	if parentTrace != nil {
		parentCtx = WithCallTrace(parentCtx, parentTrace)
		releaseTrace = parentTrace.Retain()
	}
	ctx, cancel := context.WithDeadline(parentCtx, deadline)
	s.inbound[id] = &inCall{bytes: n, deadline: deadline, cancel: cancel}
	s.inBytes += n
	s.mu.Unlock()

	go func() {
		if releaseTrace != nil {
			defer releaseTrace()
		}
		s.serve(ctx, cancel, in, n, release)
	}()
	return nil
}

// rejectRequest 在锁内保留已在途的可信父引用，并在锁外保留原拒绝与归还顺序。
func (s *Session) rejectRequest(in *Inbound, stage string, code pb.ErrorCode, message string, release func()) error {
	ctx := context.Background()
	var done func()
	if s.opt.ObserveRejected != nil {
		if parent := s.pending[in.ParentCallID]; parent != nil && parent.trace != nil {
			ctx = WithCallTrace(ctx, parent.trace)
			done = parent.trace.Retain()
		}
	}
	s.mu.Unlock()
	if release != nil {
		release()
	}
	if done != nil {
		defer done()
	}
	if s.opt.ObserveRejected != nil {
		s.opt.ObserveRejected(ctx, in, stage, code)
	}
	return s.respondErr(in.CallID, code, message)
}

// serve 执行一次对端调用并回复：Handler 返回后先移出在途表、归还预算，再经优先通道发出 RESPONSE。
func (s *Session) serve(ctx context.Context, cancel context.CancelFunc, in *Inbound, n int64, finished func()) {
	defer cancel()

	// 1. 执行 Handler；没有结果也没有错误时按 INTERNAL 回复。
	ctx = context.WithValue(ctx, inboundResponseKey{}, inboundResponse{session: s, callID: in.CallID})
	if len(TraceBytes(ctx)) == 0 {
		ctx = WithTraceID(ctx, in.TraceID)
	}
	r := s.handle(ctx, in)
	if r.Payload.SchemaID == "" && r.Err == nil {
		r.Err = &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_INTERNAL, SafeMessage: "handler returned neither a result nor an error"}
	}

	// 2. 先结束在途登记并归还预算，再回复，避免对端收到响应后立即发起的请求被已完成的调用占额。
	s.mu.Lock()
	closeAfterWrite := s.inbound[in.CallID].closeAfterWrite
	delete(s.inbound, in.CallID)
	s.inBytes -= n
	s.notifyChange()
	s.mu.Unlock()
	s.opt.Global.Release(n)
	if finished != nil {
		finished()
	}
	env := s.envelope(pb.FrameKind_FRAME_KIND_RESPONSE)
	env.InitiatorSide, env.CallId, env.Error = s.peer, in.CallID, r.Err
	setPayload(env, r.Payload)
	_ = s.enqueuePriorityFrame(priorityFrame{env: env, closeAfterWrite: closeAfterWrite})
}

// handle 调用 Handler；panic 转为 INTERNAL，不当作空成功。
func (s *Session) handle(ctx context.Context, in *Inbound) (r Response) {
	if s.opt.Handler == nil {
		return Response{Err: &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_UNSUPPORTED, SafeMessage: "this side does not accept calls"}}
	}
	defer func() {
		if p := recover(); p != nil {
			r = Response{Err: &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_INTERNAL, SafeMessage: "handler panicked"}}
		}
	}()
	return s.opt.Handler(ctx, in)
}

// respondErr 经优先通道回复对端调用 id 一个错误。
func (s *Session) respondErr(id uint64, code pb.ErrorCode, msg string) error {
	env := s.envelope(pb.FrameKind_FRAME_KIND_RESPONSE)
	env.InitiatorSide, env.CallId = s.peer, id
	env.Error = &pb.ErrorInfo{Code: code, SafeMessage: msg}
	return s.enqueuePriority(env)
}

// onResponse 用 RESPONSE 完成对应的本端调用；迟到响应计数并调用一次 Late 回调，重复或未知响应只计数。
func (s *Session) onResponse(env *pb.Envelope) error {
	if env.GetInitiatorSide() != s.opt.Local {
		return errors.New("RESPONSE initiator_side is not this side")
	}
	s.mu.Lock()
	c := s.pending[env.GetCallId()]
	s.mu.Unlock()
	response := responseOf(env)
	if c == nil || !s.complete(c, response, pb.CancelReason_CANCEL_REASON_UNSPECIFIED) {
		s.late.Add(1) // 迟到、重复或未知：不第二次完成调用
		s.mu.Lock()
		late := s.lateCallbacks[env.GetCallId()]
		delete(s.lateCallbacks, env.GetCallId())
		s.mu.Unlock()
		// 先取走回调再解锁执行，使重复响应和回调读取 Session 状态都安全。
		if late != nil {
			late(response)
		}
	}
	return nil
}

// responseOf 把 RESPONSE 帧转为调用结果：保留载荷、安全消息与 trace_id，错误码按 PublicCode 公开，原值留作诊断。
func responseOf(env *pb.Envelope) Response {
	r := Response{Payload: payloadOf(env)}
	if e := env.GetError(); e != nil {
		r.RawErrorCode = e.GetCode()
		r.Err = &pb.ErrorInfo{Code: validate.PublicCode(e.GetCode()), SafeMessage: e.GetSafeMessage(), TraceId: e.GetTraceId()}
	}
	return r
}

// onCancel 取消对端调用的 Handler ctx；找不到在途调用时只计数。
func (s *Session) onCancel(env *pb.Envelope) error {
	if env.GetInitiatorSide() != s.peer {
		return errors.New("CANCEL initiator_side is not the peer")
	}
	s.mu.Lock()
	in := s.inbound[env.GetCallId()]
	s.mu.Unlock()
	if in == nil {
		s.unknownCancel.Add(1)
		return nil
	}
	in.cancel()
	return nil
}

// fail 关闭 Session：关闭连接，未完成的本端调用以 UNAVAILABLE 结束，取消对端调用的处理。
func (s *Session) fail(err error) {
	s.closeOnce.Do(func() {
		// 1. 记录原因，并在 s.mu 下取出两个方向的在途调用快照。
		s.mu.Lock()
		s.err = err
		s.lateCallbacks = nil // 断链后收不到实际响应；运行槽由外层等进程退出后释放。
		pending := make([]*outCall, 0, len(s.pending))
		for _, c := range s.pending {
			pending = append(pending, c)
		}
		events := make([]*outCall, 0, len(s.events))
		for c := range s.events {
			events = append(events, c)
		}
		inbound := make([]*inCall, 0, len(s.inbound))
		for _, in := range s.inbound {
			inbound = append(inbound, in)
		}
		s.mu.Unlock()

		// 2. 通知读写循环退出并关闭连接，阻塞中的读写随之返回。
		close(s.done)
		_ = s.conn.Close()

		// 3. 结束本端调用（排队中的请求随之移出队列），取消对端调用的 Handler。
		for _, c := range pending {
			s.complete(c, Response{Err: &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_UNAVAILABLE, SafeMessage: "session disconnected"}, Disconnected: true}, pb.CancelReason_CANCEL_REASON_UNSPECIFIED)
		}
		for _, c := range events {
			s.finishEvent(c, callErr(pb.ErrorCode_ERROR_CODE_UNAVAILABLE, "session disconnected"))
		}
		for _, in := range inbound {
			in.cancel()
		}
	})
}
