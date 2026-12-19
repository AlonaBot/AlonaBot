// Package broker 将插件的 Service 和工具调用转发到目标插件当前已激活的 Session。
//
// [Broker.Call] 在转发前校验访问规则、编码、schema 和 JSON 语法，并保留每跳请求的关联。
// [Broker.DispatchTool] 只向工具确认所绑定的 Session 派发。SDK 负责按业务类型解码，调用与资源预算复用 wire.Session。
package broker

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/AlonaBot/AlonaBot/contracts/execution"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/metrics"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"google.golang.org/protobuf/proto"
)

const (
	invocationSchemaVersion = 1
)

// Options 提供路由依赖与 tune.Values 中的请求期限、调用链深度上限。
type Options struct {
	Router         *router.Router
	RequestTimeout time.Duration
	MaxDepth       int                                       // CALL_CHAIN_MAX_DEPTH，包含即将调用的目标插件。
	Metrics        *metrics.Counters                         // nil 时关闭原因计数。
	Agent          func(ctx context.Context) (string, error) // 解析目标与授权中的 @agent；空 ID 表示未安装。
	EnsureActive   func(ctx context.Context, pluginID string, payloadBytes int64) (release func(), err error)
	Continuations  router.Continuations // nil 时服务 Handler 不能登记延续。
}

// Broker 保存路由入口和在途转发关系；New 创建，Call 接入 Mux.Forward。
// Session 将新分配的目标 call_id 与 Request.Attach 绑定，calls 以同一附件关联源 Session/call_id。
// 业务函数在锁外执行；目标返回或调用结束时删除关联。
type Broker struct {
	router         *router.Router
	requestTimeout time.Duration
	maxDepth       int
	metrics        *metrics.Counters
	agent          func(ctx context.Context) (string, error)
	ensureActive   func(context.Context, string, int64) (func(), error)
	continuations  router.Continuations
	mu             sync.Mutex // 只保护 calls，转发期间不持锁
	calls          map[*router.Invocation]callOrigin
}

type callOrigin struct {
	caller router.Caller
	callID uint64
	target router.Caller
	cancel context.CancelFunc
	stream *serviceStream // 经 core.service.stream.call 发起时非 nil。
}

// New 按装配处传入的请求期限和调用链深度上限创建 Broker。
func New(opt Options) *Broker {
	return &Broker{router: opt.Router, requestTimeout: opt.RequestTimeout, maxDepth: opt.MaxDepth, metrics: opt.Metrics, agent: opt.Agent, ensureActive: opt.EnsureActive, continuations: opt.Continuations, calls: make(map[*router.Invocation]callOrigin)}
}

// Call 依次完成定位、访问与输入准入，再以独立编号调用目标 Session。
func (b *Broker) Call(ctx context.Context, c router.Caller, in *wire.Inbound) router.ServiceResult {
	return b.forward(ctx, c, in, nil, nil)
}

// CallSession 只向 target 绑定的 Session 转发；目标已替换时返回 UNAVAILABLE。
// 定位后持有原实例，后续替换不会使请求转发到新 Session。
func (b *Broker) CallSession(ctx context.Context, c, target router.Caller, in *wire.Inbound) wire.Response {
	return b.forward(ctx, c, in, &target, nil).Response
}

// forward 将普通、流式和固定 Session 的公开错误关联到本次请求。
func (b *Broker) forward(ctx context.Context, c router.Caller, in *wire.Inbound, target *router.Caller, stream *serviceStream) router.ServiceResult {
	result := b.call(ctx, c, in, target, stream)
	result.Response = withErrorTrace(ctx, result.Response)
	return result
}

// withErrorTrace 从可信上下文设置公开错误的调用标识，保留同帧载荷与传输结果。
func withErrorTrace(ctx context.Context, response wire.Response) wire.Response {
	if response.Err != nil {
		response.Err = proto.CloneOf(response.Err)
		response.Err.TraceId = bytes.Clone(wire.TraceBytes(ctx))
	}
	return response
}

// Release 取消以该 Session 为调用方或目标的全部在途转发，保留其他 Session 的调用。
func (b *Broker) Release(c router.Caller) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, origin := range b.calls {
		if origin.caller == c || origin.target == c {
			origin.cancel()
		}
	}
}

// locatedService 固定一次查找取得的 Service 声明与目标代次。
type locatedService struct {
	pluginID     string
	route        *pb.RouteDescriptor
	plugin       router.Plugin
	caller       router.Caller
	generation   string
	fromSnapshot bool
	fixedSession bool
}

// call 在共用期限内定位并执行转发，定位成功后交回已解析的组件和 Service 名。
func (b *Broker) call(ctx context.Context, c router.Caller, in *wire.Inbound, target *router.Caller, stream *serviceStream) router.ServiceResult {
	// 冷启动也使用本次调用开始时固定的期限。
	deadline := in.Deadline
	if deadline.IsZero() {
		deadline = time.Now().Add(b.requestTimeout)
	}
	ctx, stopDeadline := context.WithDeadline(ctx, deadline)
	defer stopDeadline()
	deadline, _ = ctx.Deadline()

	located, rejected := b.locateService(ctx, c, in.Target, target)
	if rejected != nil {
		return router.ServiceResult{Response: wire.Response{Err: rejected}}
	}

	return router.ServiceResult{
		Response: b.invokeService(ctx, c, in, located, stream, deadline),
		Provider: located.pluginID,
		Name:     located.route.GetService().GetServiceName(),
	}
}

// taskManagementService 标识仅供管理端直连的服务，供转发和发现共同排除。
func taskManagementService(pluginID, name string) bool {
	return pluginID == execution.OfficialAgentID && (name == execution.LiveTasksService || name == execution.CancelTaskService)
}

// locateService 查找目标组件和 Service；固定 Session 调用只使用传入的绑定。
func (b *Broker) locateService(ctx context.Context, c router.Caller, requested string, target *router.Caller) (locatedService, *pb.ErrorInfo) {
	// 1. 先校验目标语法并解析 Agent 别名。
	pluginID, name, ok := strings.Cut(requested, "/")
	if !ok || !validate.IsServiceName(name) {
		return locatedService{}, failure(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "invalid service target").Err
	}
	if pluginID == router.AgentAlias {
		var err *pb.ErrorInfo
		pluginID, err = router.ResolveAgent(ctx, b.agent)
		if err != nil {
			return locatedService{}, err
		}
	} else if _, err := validate.PluginID(pluginID); err != nil {
		return locatedService{}, failure(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "invalid service target").Err
	}

	// 管理服务只接受 Core 直连，别名、固定 Session 和流式调用共用此准入点。
	if taskManagementService(pluginID, name) {
		return locatedService{}, failure(pb.ErrorCode_ERROR_CODE_PERMISSION_DENIED, "task management requires core").Err
	}

	// 2. 固定当前 Session 或已提交路由快照，再匹配 Service 声明。
	var plugin router.Plugin
	var destination router.Caller
	var routes []*pb.RouteDescriptor
	var generation string
	fromSnapshot := false
	if target != nil {
		if target.PluginID != pluginID {
			b.metrics.Add(c.PluginID, "service", "offline")
			return locatedService{}, failure(pb.ErrorCode_ERROR_CODE_UNAVAILABLE, "target session does not match service target").Err
		}
		destination = *target
	} else {
		destination, ok = b.router.Caller(pluginID)
	}
	if ok {
		plugin, ok = b.router.PluginFor(destination)
	}
	if ok && plugin.Activated() {
		routes = plugin.Routes()
		generation = destination.GenerationID
	} else if target == nil && b.ensureActive != nil {
		generation, routes, ok = b.router.RouteSnapshot(pluginID)
		fromSnapshot = ok
	}
	if !ok {
		owner := c.PluginID
		if _, known := b.router.Plugin(pluginID); known {
			owner = pluginID
		}
		b.metrics.Add(owner, "service", "offline")
		return locatedService{}, failure(pb.ErrorCode_ERROR_CODE_UNAVAILABLE, "target plugin is not active").Err
	}
	if plugin != nil && !plugin.Activated() && b.ensureActive == nil {
		b.metrics.Add(pluginID, "service", "offline")
		return locatedService{}, failure(pb.ErrorCode_ERROR_CODE_UNAVAILABLE, "target plugin is not active").Err
	}

	var service *pb.RouteDescriptor
	for _, route := range routes {
		if route.GetKind() == pb.RouteKind_ROUTE_KIND_SERVICE && route.GetService().GetServiceName() == name {
			service = route
			break
		}
	}
	if service == nil {
		return locatedService{}, failure(pb.ErrorCode_ERROR_CODE_NOT_FOUND, "service not found").Err
	}

	return locatedService{pluginID: pluginID, route: service, plugin: plugin, caller: destination, generation: generation,
		fromSnapshot: fromSnapshot, fixedSession: target != nil}, nil
}

// invokeService 校验已定位的 Service，在必要时唤醒同一代次并执行调用。
func (b *Broker) invokeService(ctx context.Context, c router.Caller, in *wire.Inbound, located locatedService, stream *serviceStream, deadline time.Time) wire.Response {
	pluginID, service := located.pluginID, located.route
	plugin, destination := located.plugin, located.caller

	// 1. 流式调用要求服务声明了增量 Schema；再做访问检查，Caller 来自认证 Session，Core 与本插件始终满足缺省访问规则。
	spec := service.GetService()
	if stream != nil && spec.GetDeltaSchemaId() == "" {
		return failure(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "service does not declare stream deltas")
	}
	if rejected := b.checkServiceInput(ctx, c.PluginID, pluginID, in, service); rejected != nil {
		return wire.Response{Err: rejected}
	}
	payload := in.Payload

	// 2. 在唤醒目标前派生可信调用上下文，并拒绝超深或不允许重入的调用链。
	invocation, trusted, rejected := b.serviceInvocation(c, pluginID, in, spec)
	if rejected != nil {
		return wire.Response{Err: rejected}
	}

	// 准入全部通过后才唤醒；等待不持转发表锁，也不占目标 Session 的业务槽。
	if b.ensureActive != nil && !located.fixedSession {
		release, err := b.ensureActive(ctx, pluginID, int64(len(payload.Bytes)))
		if err != nil {
			code := wire.CodeOf(err)
			if code == pb.ErrorCode_ERROR_CODE_UNSPECIFIED {
				code = pb.ErrorCode_ERROR_CODE_UNAVAILABLE
			}
			return failure(code, err.Error())
		}
		defer release()
		var ok bool
		destination, ok = b.router.Caller(pluginID)
		if !ok || destination.GenerationID != located.generation {
			return failure(pb.ErrorCode_ERROR_CODE_UNAVAILABLE, "service generation changed during wake")
		}
		plugin, ok = b.router.PluginFor(destination)
		if !ok || !plugin.Activated() || !slices.ContainsFunc(plugin.Routes(), func(current *pb.RouteDescriptor) bool { return proto.Equal(current, service) }) {
			return failure(pb.ErrorCode_ERROR_CODE_UNAVAILABLE, "service route changed during wake")
		}
		if located.fromSnapshot {
			activeGeneration, committed, exists := b.router.RouteSnapshot(pluginID)
			if !exists || activeGeneration != located.generation || !slices.ContainsFunc(committed, func(current *pb.RouteDescriptor) bool { return proto.Equal(current, service) }) {
				return failure(pb.ErrorCode_ERROR_CODE_UNAVAILABLE, "committed service route changed during wake")
			}
		}
		allowed, accessError := b.callable(ctx, service.GetService(), c.PluginID, pluginID)
		if accessError != nil {
			return wire.Response{Err: accessError}
		}
		if !allowed {
			return failure(pb.ErrorCode_ERROR_CODE_PERMISSION_DENIED, "service access denied after wake")
		}
	}

	// 3. 按已核对的路由编码请求。流式调用还须核对目标 Session 的能力；未声明增量的普通服务可登记一次延续。
	request, outbound, rejected := b.encodeServiceInvocation(destination, service, stream, payload, invocation, trusted)
	if rejected != nil {
		return wire.Response{Err: rejected}
	}
	invocation.RouteID = service.GetRouteId()
	if stream == nil && spec.GetDeltaSchemaId() == "" && b.continuations != nil {
		invocation.ServiceContinuation = b.serviceContinuation(invocation, plugin, destination, request)
		invocation.OnContinuation = invocation.Begin
	}

	// 4. wire.Session 为本跳分配 call_id，并将它与此附件绑定；不回填源请求编号。
	ctx, finish, rejected := b.beginCall(ctx, plugin, invocation, callOrigin{caller: c, callID: in.CallID, target: destination, stream: stream})
	if rejected != nil {
		if rejected.GetCode() == pb.ErrorCode_ERROR_CODE_UNAVAILABLE {
			b.metrics.Add(pluginID, "service", "offline")
		} else {
			b.metrics.Add(pluginID, "service", "cancelled")
		}
		return wire.Response{Err: rejected}
	}
	defer finish()

	response, err := plugin.Call(ctx, wire.Request{Target: service.GetRouteId(), Deadline: deadline, Attach: invocation,
		Payload: outbound})

	// 5. 保留目标的业务错误与有效载荷；成功结果必须符合声明的输出契约，校验通过后才启动已登记的延续。
	// 延续可能早于调用方收到本次响应开始执行。
	result := b.serviceResult(pluginID, spec.GetServiceName(), service, response, err)
	if invocation.ServiceContinuation != nil {
		b.continuations.Finished(invocation, result.Err == nil)
	}
	return result
}

// serviceContinuation 返回按原服务路由重发延续的函数。延续沿用原调用的可信上下文与调用链，
// 标记为延续调用，目标 Session 已替换或释放时返回 UNAVAILABLE。
func (b *Broker) serviceContinuation(invocation *router.Invocation, plugin router.Plugin, destination router.Caller, request *pb.ServiceInvocation) func(context.Context, uint64, time.Time) (wire.Response, error) {
	return func(ctx context.Context, continuationOf uint64, deadline time.Time) (wire.Response, error) {
		// 1. 带上原调用编号重新编码同一请求。
		resend := proto.CloneOf(request)
		resend.ContinuationOf = proto.Uint64(continuationOf)
		payload, rejected := marshalServiceInvocation(destination.PluginID, resend)
		if rejected != nil {
			return wire.Response{Err: rejected}, nil
		}

		// 2. 派生延续调用：保留原身份与根调用，延续内不能再次登记延续。
		next := &router.Invocation{Definitions: invocation.Definitions, ProfileID: invocation.ProfileID, Root: invocation.Root, Depth: invocation.Depth, PluginID: invocation.PluginID,
			Event: invocation.Event, DefaultTarget: invocation.DefaultTarget, Chain: slices.Clone(invocation.Chain), Scopes: slices.Clone(invocation.Scopes),
			SendForbidden: invocation.SendForbidden, ToolCall: invocation.ToolCall, CheckingToolVisibility: invocation.CheckingToolVisibility,
			RouteID: invocation.RouteID, Continuation: true}
		ctx, finish, rejected := b.beginCall(ctx, plugin, next, callOrigin{target: destination})
		if rejected != nil {
			return wire.Response{Err: rejected}, nil
		}
		defer finish()

		// 3. 重发到原服务路由，响应只交给延续管理记录结果。
		return plugin.Call(ctx, wire.Request{Target: request.GetRouteId(), Deadline: deadline, Attach: next, Payload: payload})
	}
}

// serviceInvocation 从 Core 持有的父附件派生本跳可信上下文，并检查环路与深度。
// 每次复制祖先链和权限范围，防止独立并发调用修改同一底层切片。
func (b *Broker) serviceInvocation(c router.Caller, pluginID string, in *wire.Inbound, spec *pb.ServiceSpec) (*router.Invocation, *pb.InvocationContext, *pb.ErrorInfo) {
	invocation := &router.Invocation{ProfileID: "default", PluginID: pluginID, Depth: 2}
	trusted := &pb.InvocationContext{}
	if parent, ok := router.ParentInvocation(in); ok {
		trusted.Actor = parent.Event.GetActor()
		trusted.DefaultTarget = parent.DefaultTarget
		trusted.ChatType = parent.Event.GetChatType()
		invocation.Chain = slices.Clone(parent.Chain)
		invocation.Scopes = slices.Clone(parent.Scopes)
		invocation.SendForbidden = parent.SendForbidden
		invocation.ToolCall = parent.ToolCall
		invocation.CheckingToolVisibility = parent.CheckingToolVisibility
		invocation.Event, invocation.Definitions = parent.Event, parent.Definitions
		invocation.DefaultTarget = parent.DefaultTarget
		invocation.Depth = parent.Depth + 1
		invocation.ProfileID, invocation.Root = parent.ProfileID, parent.Root
	}

	invocation.Chain = append(invocation.Chain, c.PluginID)

	if !spec.GetReentrant() && slices.Contains(invocation.Chain, pluginID) {
		b.metrics.Add(pluginID, "service", "cycle")
		return nil, nil, failure(pb.ErrorCode_ERROR_CODE_CALL_CYCLE, "service call chain contains target plugin").Err
	}
	if invocation.Depth > b.maxDepth {
		b.metrics.Add(pluginID, "service", "depth")
		return nil, nil, failure(pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, "service call chain exceeds maximum depth").Err
	}
	return invocation, trusted, nil
}

// encodeServiceInvocation 为目标 Session 构造并编码 ServiceInvocation，同时交回请求供服务延续重发；流式模式另写入增量契约。
func (b *Broker) encodeServiceInvocation(destination router.Caller, service *pb.RouteDescriptor, stream *serviceStream, payload wire.Payload, invocation *router.Invocation, trusted *pb.InvocationContext) (*pb.ServiceInvocation, wire.Payload, *pb.ErrorInfo) {
	spec := service.GetService()
	if invocation.ProfileID != "default" {
		trusted.ProfileId = invocation.ProfileID
	}
	trusted.PluginChain = invocation.Chain
	trusted.Scopes = invocation.Scopes
	trusted.SendForbidden = invocation.SendForbidden
	request := &pb.ServiceInvocation{RouteId: service.GetRouteId(), Context: trusted, Encoding: payload.Encoding, SchemaId: payload.SchemaID, SchemaVersion: payload.SchemaVersion, Payload: payload.Bytes}

	// 流式调用要求目标 Session 已协商 service_stream，并写入 Core 分配的 stream_id 与服务声明的增量编码和 Schema。
	if stream != nil {
		if !b.router.SupportsCapability(destination, validate.CapabilityServiceStream, validate.ServiceCapabilityVersion) {
			return nil, wire.Payload{}, failure(pb.ErrorCode_ERROR_CODE_UNSUPPORTED, fmt.Sprintf("target session has not negotiated %s@%d", validate.CapabilityServiceStream, validate.ServiceCapabilityVersion)).Err
		}
		request.StreamId = stream.id
		stream.encoding = spec.GetEncoding()
		stream.schemaID = spec.GetDeltaSchemaId()
		stream.schemaVersion = spec.GetDeltaSchemaVersion()
	}

	encoded, rejected := marshalServiceInvocation(destination.PluginID, request)
	return request, encoded, rejected
}

// marshalServiceInvocation 按调用信封契约编码 request；编码失败时记录日志并只返回内部错误。
func marshalServiceInvocation(pluginID string, request *pb.ServiceInvocation) (wire.Payload, *pb.ErrorInfo) {
	encoded, err := proto.Marshal(request)
	if err != nil {
		slog.Error(fmt.Sprintf("Failed to encode the invocation of route %s for component %s: %v", request.GetRouteId(), pluginID, err), "plugin_id", pluginID, "route_id", request.GetRouteId(), "error", err)
		return wire.Payload{}, failure(pb.ErrorCode_ERROR_CODE_INTERNAL, "encode service invocation failed").Err
	}
	return wire.Payload{Encoding: pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF, SchemaID: validate.SchemaID(request), SchemaVersion: invocationSchemaVersion, Bytes: encoded}, nil
}

// checkServiceInput 在唤醒前核对认证调用方的服务访问权、父调用权限和输入载荷。
func (b *Broker) checkServiceInput(ctx context.Context, callerID, pluginID string, in *wire.Inbound, service *pb.RouteDescriptor) *pb.ErrorInfo {
	spec := service.GetService()
	allowed, accessError := b.callable(ctx, spec, callerID, pluginID)
	if accessError != nil {
		return accessError
	}
	if !allowed {
		b.metrics.Add(pluginID, "service", "denied")
		return failure(pb.ErrorCode_ERROR_CODE_PERMISSION_DENIED, "service access denied").Err
	}

	var granted []string
	if parent, ok := router.ParentInvocation(in); ok {
		granted = parent.Event.GetActor().GetPermissions()
	}
	if !router.HasRequiredPermission(service.GetRequiredPermissions(), granted) {
		b.metrics.Add(pluginID, "service", "denied")
		return failure(pb.ErrorCode_ERROR_CODE_PERMISSION_DENIED, "service permission denied").Err
	}

	payload := in.Payload
	if payload.Encoding != spec.GetEncoding() || payload.SchemaID != service.GetInputSchemaId() || payload.SchemaVersion != service.GetInputSchemaVersion() {
		return failure(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "service input does not match registered encoding or schema").Err
	}

	// Service 准入按约定复查 UTF-8 JSON；json.Valid 本身接受无效 UTF-8 字符串。
	if payload.Encoding == pb.PayloadEncoding_PAYLOAD_ENCODING_JSON && !validJSON(payload.Bytes) {
		return failure(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "service input is not valid UTF-8 JSON").Err
	}

	return nil
}

// serviceResult 保留失败调用的业务载荷，成功时要求输出符合服务声明。
func (b *Broker) serviceResult(pluginID, name string, service *pb.RouteDescriptor, response wire.Response, err error) wire.Response {
	spec := service.GetService()
	if response.Err != nil || err != nil {
		code := validate.PublicCode(wire.CodeOf(err))
		message := "service call failed"
		if response.Err != nil {
			code = validate.PublicCode(response.Err.GetCode())
			message = response.Err.GetSafeMessage()
		}
		switch code {
		case pb.ErrorCode_ERROR_CODE_CANCELLED, pb.ErrorCode_ERROR_CODE_DEADLINE_EXCEEDED, pb.ErrorCode_ERROR_CODE_UNAVAILABLE:
			b.metrics.Add(pluginID, "service", "cancelled")
		case pb.ErrorCode_ERROR_CODE_RESOURCE_EXHAUSTED:
			b.metrics.Add(pluginID, "service", "dropped_budget")
		}
		if code == pb.ErrorCode_ERROR_CODE_INTERNAL {
			slog.Error(fmt.Sprintf("Service %s of component %s failed: %s", name, pluginID, message), "plugin_id", pluginID, "service_name", name, "error", err, "remote_error", message)
			message = "service call failed"
		}
		// 重新构造公开错误，避免透传远端未知字段；业务载荷仍随错误保留。
		response.Err = &pb.ErrorInfo{Code: code, SafeMessage: message}
		return response
	}

	out := response.Payload
	if out.Encoding != spec.GetEncoding() || out.SchemaID != service.GetOutputSchemaId() || out.SchemaVersion != service.GetOutputSchemaVersion() || out.Encoding == pb.PayloadEncoding_PAYLOAD_ENCODING_JSON && !validJSON(out.Bytes) {
		slog.Warn(fmt.Sprintf("Service %s of component %s returned output that does not match its registered encoding or schema", name, pluginID), "plugin_id", pluginID, "service_name", name)
		return failure(pb.ErrorCode_ERROR_CODE_INTERNAL, "service output does not match registered encoding or schema")
	}
	return response
}

// beginCall 与 Release 串行复核源与目标绑定；成功时登记 calls 并保留根引用，由 finish 取消、移除本次登记和释放引用。
// ctx 已取消或绑定失效时返回公开错误，不登记调用。
func (b *Broker) beginCall(ctx context.Context, plugin router.Plugin, invocation *router.Invocation, origin callOrigin) (context.Context, func(), *pb.ErrorInfo) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, nil, contextError(err)
	}
	if _, current := b.router.PluginFor(origin.target); !current || !plugin.Activated() {
		return nil, nil, &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_UNAVAILABLE, SafeMessage: "target session is no longer active"}
	}
	if origin.caller.PluginID != "" {
		if _, current := b.router.PluginFor(origin.caller); !current {
			return nil, nil, &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_CANCELLED, SafeMessage: "caller session is no longer active"}
		}
	}

	ctx, origin.cancel = context.WithCancel(ctx)
	b.calls[invocation] = origin
	end := invocation.Begin()
	return ctx, func() {
		end()
		origin.cancel()
		b.mu.Lock()
		delete(b.calls, invocation)
		b.mu.Unlock()
	}, nil
}

// contextError 将 context 的结束原因映射成公开的取消或期限错误。
func contextError(err error) *pb.ErrorInfo {
	code := pb.ErrorCode_ERROR_CODE_CANCELLED
	if err == context.DeadlineExceeded {
		code = pb.ErrorCode_ERROR_CODE_DEADLINE_EXCEEDED
	}
	return &pb.ErrorInfo{Code: code, SafeMessage: err.Error()}
}

// failure 构造不带业务载荷的转发错误。
func failure(code pb.ErrorCode, message string) wire.Response {
	return wire.Response{Err: &pb.ErrorInfo{Code: code, SafeMessage: message}}
}

// validJSON 判断载荷是否同时符合 UTF-8 与 JSON 语法。
func validJSON(b []byte) bool { return utf8.Valid(b) && json.Valid(b) }
