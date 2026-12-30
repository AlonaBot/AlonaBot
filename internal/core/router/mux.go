// Package router 提供 Core 的可信调用身份、固定服务分流与标准事件派发。
//
// [Caller] 绑定一次插件 Session；[Invocation] 保存在 Core 发起的父请求附件中。
// [Mux] 将插件请求交给固定服务或 Service Broker，身份由装配时的 For 参数决定。
// [Router] 按优先级、插件与路由 ID 顺序调用已激活的 [Plugin]，遵循传播停止标记。
package router

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/adapter"
	"github.com/AlonaBot/AlonaBot/internal/core/component/session"
	"github.com/AlonaBot/AlonaBot/internal/core/tracing"
	"github.com/AlonaBot/AlonaBot/internal/shared/logscope"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
	"google.golang.org/protobuf/proto"
)

const sessionKeyBytes = 16

// Caller 是分流器从已认证连接取得的身份，私有服务也使用同一份身份。
type Caller = session.Identity

// DebugCallerID 标识经管理认证创建的调试调用者。
const DebugCallerID = "@debug"

// NewCaller 为插件的本次启动生成 16 字节随机值的十六进制 SessionKey。
func NewCaller(pluginID, generationID string) Caller {
	key := make([]byte, sessionKeyBytes)
	rand.Read(key)
	return Caller{PluginID: pluginID, GenerationID: generationID, SessionKey: hex.EncodeToString(key)}
}

// Invocation 保存派发时的可信事件与默认目标，通过 Request.Attach 绑定父调用。
type Invocation struct {
	ServiceCaller    Caller               // 直接发起服务调用的认证 Session，用于复核返回媒体的接收方。
	Definitions      *adapter.Definitions // 与 Event 同属接收 Session 的只读定义。
	ProfileID        string               // Core 内部使用 default，编码时使用空串。
	Root             *Invocation          // 根调用指向自身，派生调用保留同一根。
	OnFinished       func()               // 全部派生调用及延续释放后在锁外调用一次。
	finishMu         sync.Mutex           // 仅根使用，保护引用计数与结束回调。
	finishReferences int

	OnContinuation         func() func()   // 登记时保留分发关联，返回的函数在取消或延续完成后释放。
	OnWait                 func()          // 实际登记等待后通知。
	OnWaitMatch            func(*pb.Event) // 交付等待结果前切换到命中事件的关联。
	dispatch               *dispatchCall
	PluginID               string
	Event                  *pb.Event
	DefaultTarget          *pb.Target
	Chain                  []string  // 祖先插件链，最早者在前，不含当前插件。
	Depth                  int       // 累计插件调用深度，包含当前插件与自身工具跳转；Core 入站根为 0，只由 Core 设置。
	Scopes                 []string  // Core 授予本次调用的权限范围。
	SendForbidden          bool      // 出站 Hook 调用为 true；只由 Core 设置
	RouteID                string    // 被调用的 route_id。
	Continuation           bool      // 本调用为延续调用。
	ToolCall               *ToolCall // 所属工具调用，派生调用沿用回执记录；nil 表示不在工具调用内。
	checkingAvailability   bool      // 阻止判断回调递归查询命令目录。
	CheckingToolVisibility bool      // 判断期间的派生调用也禁止查询工具目录。
	candidate              candidate
	request                *pb.HandlerRequest // 保留原参数与已为所属 Session 准备的事件。

	// ServiceContinuation 由 Broker 为普通服务调用设置，按原路由重发服务延续；nil 表示本调用不支持服务延续。
	ServiceContinuation func(ctx context.Context, continuationOf uint64, deadline time.Time) (wire.Response, error)
}

// EventHandler 报告本调用是否为 Router 派发的事件或命令 Handler；只有这类调用能经 CallContinuation 重发。
func (inv *Invocation) EventHandler() bool { return inv.request != nil }

// ParentInvocation 读取 Router 发起子调用时存入的可信父调用附件。
// 附件缺失或类型不符时返回 nil、false。
func ParentInvocation(in *wire.Inbound) (*Invocation, bool) {
	parent, ok := in.ParentAttach.(*Invocation)
	return parent, ok
}

// ServiceFunc 接收固定 Caller 与经过 Session 校验的插件请求。
type ServiceFunc func(ctx context.Context, c Caller, in *wire.Inbound) wire.Response

// ServiceHandler 返回固定服务的 Wire 响应及仅供 Core 消费的业务结果。
type ServiceHandler func(ctx context.Context, c Caller, in *wire.Inbound) ServiceResult

// Mux 并发安全地保存固定服务注册；服务函数在锁外执行。
type Mux struct {
	mu       sync.RWMutex // 保护 services 与 forward，不跨服务调用持锁
	services map[string]ServiceHandler
	forward  ServiceHandler
	trace    tracing.Recorder
}

// NewMux 创建空的固定服务分流器。
func NewMux() *Mux { return &Mux{services: make(map[string]ServiceHandler)} }

// Trace 在发布固定服务之前绑定所属 Core 的追踪入口。
func (m *Mux) Trace(recorder tracing.Recorder) { m.trace = recorder }

// NewPrivate 为单个 Session 创建私有服务分流器，沿用本 Core 的追踪入口。
func (m *Mux) NewPrivate() *Mux {
	private := NewMux()
	private.Trace(m.trace)
	return private
}

// Handle 注册固定服务；同名重复注册时 panic。
func (m *Mux) Handle(name string, fn ServiceFunc) {
	m.HandleResult(name, func(ctx context.Context, caller Caller, in *wire.Inbound) ServiceResult {
		return ServiceResult{Response: fn(ctx, caller, in)}
	})
}

// HandleResult 登记附带内部业务结果的固定服务；同名重复注册时 panic。
func (m *Mux) HandleResult(name string, fn ServiceHandler) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, exists := m.services[name]; exists {
		panic("duplicate Core service: " + name)
	}
	m.services[name] = fn
}

// Forward 设置跨插件 Service 的转交入口；固定服务始终优先。
func (m *Mux) Forward(fn ServiceHandler) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.forward = fn
}

// For 将调用身份固定到一个 Session；含 / 的未知目标交给 Forward，其余返回 NOT_FOUND。
func (m *Mux) For(c Caller) wire.Handler {
	return func(ctx context.Context, in *wire.Inbound) wire.Response { return m.Call(ctx, c, in) }
}

// Call 使用同一入口执行组件请求与 Core 自己的发送服务调用。
func (m *Mux) Call(ctx context.Context, c Caller, in *wire.Inbound) wire.Response {
	m.mu.RLock()
	fn, fixed := m.services[in.Target]
	if !fixed && strings.Contains(in.Target, "/") {
		fn = m.forward
	}
	m.mu.RUnlock()

	if fn == nil {
		return wire.Response{Err: &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_NOT_FOUND, SafeMessage: "Core service not found"}}
	}
	if in.TraceID != nil && wire.TraceID(ctx) == "" {
		ctx = wire.WithTraceID(ctx, in.TraceID)
	}
	ctx = m.trace.Context(ctx)

	operation, rule := captureFor(in.Target, fixed, !fixed, false)
	if rule.skip {
		ctx, leave := logscope.Enter(ctx)
		defer leave()
		result := fn(ctx, c, in)
		if rule.delta && result.Err == nil {
			tracing.From(ctx).AcceptDelta()
		}
		return result.Response
	}
	step := tracing.Step{Category: rule.category, Operation: operation, Source: c.PluginID}
	return tracing.Record(ctx, step, func(ctx context.Context) ServiceResult {
		return fn(ctx, c, in)
	}, rule.outcome).Response
}

// RecordRejected 保存已识别业务请求的早期拒绝，不重新运行准入。
func (m *Mux) RecordRejected(ctx context.Context, caller Caller, in *wire.Inbound, stage string, code pb.ErrorCode) {
	if m.trace.Store == nil {
		return
	}
	m.mu.RLock()
	_, fixed := m.services[in.Target]
	forwarded := m.forward != nil && strings.Contains(in.Target, "/")
	m.mu.RUnlock()

	operation, rule := captureFor(in.Target, fixed, forwarded, true)
	if rule.skip && (!fixed || rule.category == "") && !rule.adapter {
		return
	}
	ctx = m.trace.Context(wire.WithTraceID(ctx, in.TraceID))
	step := tracing.Step{Category: rule.category, Operation: operation, Source: caller.PluginID}
	tracing.Record(ctx, step, func(context.Context) tracing.Outcome {
		outcome := tracing.Result(wire.Response{Err: &pb.ErrorInfo{Code: code}}, nil)
		outcome.Reason = stage
		switch code {
		case pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, pb.ErrorCode_ERROR_CODE_RESOURCE_EXHAUSTED:
			outcome.Status = tracing.Denied
		}
		return outcome
	}, func(outcome tracing.Outcome) tracing.Outcome { return outcome })
}

// Begin 保留根调用，返回在当前调用结束时释放引用的函数。
// 派生附件先继承 Root；根附件在首次调用前由其所有者初始化。
func (inv *Invocation) Begin() func() {
	if inv.Root == nil {
		inv.Root = inv
	}
	root := inv.Root
	root.finishMu.Lock()
	root.finishReferences++
	root.finishMu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			root.finishMu.Lock()
			root.finishReferences--
			var finished func()
			if root.finishReferences == 0 {
				finished = root.OnFinished
				root.OnFinished = nil
			}
			root.finishMu.Unlock()
			if finished != nil {
				finished()
			}
		})
	}
}

// AfterFinished 将回调加入根调用的结束通知；根已结束时立即在锁外执行。
func (inv *Invocation) AfterFinished(finished func()) {
	root := inv.Root
	root.finishMu.Lock()
	if root.finishReferences == 0 {
		root.finishMu.Unlock()
		finished()
		return
	}
	previous := root.OnFinished
	root.OnFinished = func() {
		if previous != nil {
			previous()
		}
		finished()
	}
	root.finishMu.Unlock()
}

// ReplySender 以触发路由的身份和调用上下文发送回复，失败时保留部分回执。
type ReplySender func(context.Context, Caller, *Invocation, *pb.SendRequest) (*pb.SendResult, *pb.ErrorInfo)

// BindReplySender 将固定的发送服务绑定到回复入口，沿用服务调用的追踪和权限检查。
func BindReplySender(send ServiceFunc) ReplySender {
	return func(ctx context.Context, caller Caller, parent *Invocation, request *pb.SendRequest) (*pb.SendResult, *pb.ErrorInfo) {
		encoded, err := proto.Marshal(request)
		if err != nil {
			return nil, &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_INTERNAL, SafeMessage: fmt.Sprintf("encode reply: %v", err)}
		}
		response := send(ctx, caller, &wire.Inbound{Target: wire.ServiceSend, ParentAttach: parent, Payload: wire.Payload{Encoding: pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF, SchemaID: validate.SchemaID(request), SchemaVersion: handlerSchemaVersion, Bytes: encoded}})

		result := &pb.SendResult{}
		if err := proto.Unmarshal(response.Payload.Bytes, result); err != nil {
			slog.Warn(fmt.Sprintf("Failed to decode the reply receipt for component %s: %v", caller.PluginID, err), "error", err)
		}

		return result, response.Err
	}
}
