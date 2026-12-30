package tool

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/AlonaBot/AlonaBot/contracts/execution"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/adapter"
	"github.com/AlonaBot/AlonaBot/internal/core/buttons"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
	"github.com/google/jsonschema-go/jsonschema"
	"google.golang.org/protobuf/proto"
)

// InvokeOptions 提供工具转发与 Core 直接确认所需的装配依赖。
type InvokeOptions struct {
	// Dispatch 执行工具并返回调用期间的发送回执，失败时保留回执，仅成功时返回结束请求。
	Dispatch func(ctx context.Context, caller, destination router.Caller, in *wire.Inbound, route *pb.RouteDescriptor, arguments []byte) (wire.Response, []*pb.SendResult, bool)
	// EnsureActive 唤醒休眠组件。第三个参数是请求原始参数的字节数，用来计算唤醒预算。
	// 首次返回值是在请求结束时调用的释放函数。
	EnsureActive func(context.Context, string, int64) (func(), error)
	Adapters     *adapter.Registry
	Buttons      *buttons.Service
	// CheckSessionAccess 检查能否在该会话发确认，以及能否接受该会话的按钮点击。
	// 它不批准动作目标。
	CheckSessionAccess func(context.Context, *pb.Target) *pb.ErrorInfo
	ConfirmTimeout     time.Duration // 确认等待上限，同时受父调用期限约束。
	DefaultLocale      func() string // 每次确认读取当前 Core 设置
}

// RegisterInvoke 在服务开始接收请求前注册调用入口和确认按钮回调。
// 普通工具和平台动作共用确认记录。如果原始调用取消或到期，两者都停止等待。
func (c *Catalog) RegisterInvoke(m *router.Mux, opt InvokeOptions) {
	i := &invoker{catalog: c, options: opt, pending: make(map[string]*confirmation), voided: make(map[*router.Invocation]int)}
	c.invoker = i
	opt.Buttons.OnConfirm(i.clicked)
	c.confirmAction = i.confirmation
	m.HandleResult(wire.ServiceToolInvoke, i.invoke)
	m.Handle(wire.ServiceToolTerminate, terminateTool)
	m.Handle(wire.ServiceToolConfirm, i.confirm)
	m.Handle(execution.VoidConfirmations, i.void)
}

// terminateTool 只记录直接父工具的请求，是否结束本轮由调用方决定。
func terminateTool(_ context.Context, _ router.Caller, in *wire.Inbound) wire.Response {
	if err := decodeRequest(in, &pb.ToolTerminateRequest{}); err != nil {
		return wire.Response{Err: err}
	}
	parent, ok := router.ParentInvocation(in)
	if !ok || !parent.TerminateTool() {
		return failure(pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, "terminate requires an active tool callback")
	}
	return toolResponse(&pb.ToolTerminateResponse{})
}

// invoke 对可信父调用执行已通过工具访问、策略和参数校验的请求；在线提供方只允许原 Session 和原路由，休眠提供方只允许唤醒后的同代次同路由。
func (i *invoker) invoke(ctx context.Context, caller router.Caller, in *wire.Inbound) (result router.ServiceResult) {
	defer func() {
		if ctx.Err() != nil && result.Payload.SchemaID == "" {
			result.Response = contextFailure(ctx)
		}
	}()

	request := &pb.ToolInvokeRequest{}
	if err := decodeRequest(in, request); err != nil {
		return router.ServiceResult{Response: wire.Response{Err: err}}
	}
	pluginID, name, _ := strings.Cut(request.GetName(), "/")
	routes, destination, generation := i.catalog.router.CallablePluginRoutes(pluginID)

	route := toolRoute(routes, name)
	if route == nil {
		return router.ServiceResult{Response: failure(pb.ErrorCode_ERROR_CODE_NOT_FOUND, "tool not found")}
	}

	// 没有访问权时也返回未找到，不暴露该工具是否已注册。
	allowed, err := i.catalog.accessible(ctx, route, caller.PluginID, pluginID, true, nil)
	if err != nil {
		return router.ServiceResult{Response: failure(pb.ErrorCode_ERROR_CODE_INTERNAL, "resolve tool access: "+err.Error())}
	}
	if !allowed {
		return router.ServiceResult{Response: failure(pb.ErrorCode_ERROR_CODE_NOT_FOUND, "tool not found"), AccessHidden: true}
	}

	located := locatedTool{route: route, destination: destination, generation: generation, pluginID: pluginID, name: name}
	response := i.invokeAccessible(ctx, caller, in, request, located)
	return router.ServiceResult{Response: response, Name: route.GetRouteId()}
}

// locatedTool 固定一次定位取得的工具声明与在线绑定或待唤醒代次。
type locatedTool struct {
	route       *pb.RouteDescriptor
	destination router.Caller // 在线组件使用此连接；休眠组件要等唤醒后再取连接。
	generation  string        // 只在组件休眠时使用；唤醒后的组件必须仍是这一代。
	pluginID    string
	name        string
}

// invokeAccessible 按已定位工具的策略校验参数、确认并执行。
func (i *invoker) invokeAccessible(ctx context.Context, caller router.Caller, in *wire.Inbound, request *pb.ToolInvokeRequest, located locatedTool) wire.Response {
	route, destination := located.route, located.destination
	spec := route.GetTool()

	// 1. 先按原始调用的 Profile 决定能不能继续。拒绝的请求不校验参数，也不唤醒组件。
	view, err := i.catalog.resolveProfilePolicy(ctx, in)
	if err != nil {
		return failure(pb.ErrorCode_ERROR_CODE_INTERNAL, "read profile policies: "+err.Error())
	}
	rule, err := i.catalog.toolRule(ctx, located.pluginID, located.name)
	if err != nil {
		return failure(pb.ErrorCode_ERROR_CODE_INTERNAL, "read tool policy: "+err.Error())
	}
	policy, err := view.effective(located.pluginID, located.name, false, spec.GetDefaultPolicy(), func() (pb.ToolPolicy, error) {
		return rule.Policy, nil
	})
	if err != nil {
		return failure(pb.ErrorCode_ERROR_CODE_INTERNAL, "read tool policy: "+err.Error())
	}
	if policy == pb.ToolPolicy_TOOL_POLICY_DENY {
		return failure(pb.ErrorCode_ERROR_CODE_PERMISSION_DENIED, "tool policy denies invocation")
	}

	// 2. 在向用户确认前核对动作参数和发起者权限。确认内容和最终请求使用同一份原始 JSON。
	arguments := request.GetArgumentsJson()
	if safe := checkToolArguments(request.GetName(), route, arguments); safe != nil {
		return wire.Response{Err: safe}
	}

	parent, _ := router.ParentInvocation(in)
	checkPermission := func(confirmed bool) *pb.ErrorInfo {
		allowed, err := i.catalog.accessible(ctx, route, caller.PluginID, located.pluginID, false, parent)
		if err != nil {
			return &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_INTERNAL, SafeMessage: "resolve tool access: " + err.Error()}
		}
		if !allowed {
			return &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_PERMISSION_DENIED, SafeMessage: "tool permission denied"}
		}
		latestRule, err := i.catalog.toolRule(ctx, located.pluginID, located.name)
		if err != nil {
			return &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_INTERNAL, SafeMessage: "read tool policy: " + err.Error()}
		}
		if confirmed {
			if safe := i.catalog.checkAfterConfirmation(ctx, in, located.pluginID, located.name, false, latestRule.Policy); safe != nil {
				return safe
			}
		}
		if !allowsUser(latestRule.Permissions, parent) {
			return &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_PERMISSION_DENIED, SafeMessage: "tool permission denied"}
		}
		return nil
	}
	if denied := checkPermission(false); denied != nil {
		return wire.Response{Err: denied}
	}

	// 3. 若需要确认，询问原会话的用户。原始调用取消或到期时停止等待。
	var decision *pb.ErrorInfo
	if policy == pb.ToolPolicy_TOOL_POLICY_CONFIRM {
		var decided bool
		decided, decision = i.confirmation(ctx, caller, parent, request.GetName(), arguments, true, request.GetApprovedByModel())
		if !decided {
			return wire.Response{Err: decision}
		}
	}
	if ctx.Err() != nil {
		return contextFailure(ctx)
	}

	// 4. 等待后再检查双方的连接和路由。只有确认通过才会唤醒休眠组件，且只能唤醒先前选定的代次。
	if plugin, current := i.catalog.router.PluginFor(caller); !current || !plugin.Activated() {
		return failure(pb.ErrorCode_ERROR_CODE_CANCELLED, "caller session is no longer active")
	}

	if located.generation != "" {
		if decision != nil {
			return wire.Response{Err: decision}
		}
		if !i.matchesSnapshot(located.pluginID, located.generation, located.name, route) {
			return failure(pb.ErrorCode_ERROR_CODE_UNAVAILABLE, "committed tool route changed before wake")
		}

		release, err := i.options.EnsureActive(ctx, located.pluginID, int64(len(arguments)))
		if err != nil {
			code := wire.CodeOf(err)
			if code == pb.ErrorCode_ERROR_CODE_UNSPECIFIED {
				code = pb.ErrorCode_ERROR_CODE_UNAVAILABLE
			}

			return failure(code, err.Error())
		}
		defer release()

		var ok bool
		destination, ok = i.catalog.router.Caller(located.pluginID)
		if !ok || destination.GenerationID != located.generation || !i.matchesSnapshot(located.pluginID, located.generation, located.name, route) {
			return failure(pb.ErrorCode_ERROR_CODE_UNAVAILABLE, "committed tool route or generation changed during wake")
		}
	}

	current, ok := i.catalog.router.PluginFor(destination)
	if !ok || !current.Activated() || !proto.Equal(toolRoute(current.Routes(), located.name), route) {
		return failure(pb.ErrorCode_ERROR_CODE_UNAVAILABLE, "tool route or session changed before dispatch")
	}
	if decision != nil {
		return wire.Response{Err: decision}
	}

	if located.generation != "" || policy == pb.ToolPolicy_TOOL_POLICY_CONFIRM {
		if denied := checkPermission(policy == pb.ToolPolicy_TOOL_POLICY_CONFIRM); denied != nil {
			return wire.Response{Err: denied}
		}
	}

	// 5. 交给 Broker 执行，它在登记调用时再次核对双方的连接。保留工具的部分结果、发送回执和原错误。
	response, deliveries, terminate := i.options.Dispatch(ctx, caller, destination, in, route, []byte(arguments))
	if response.Err == nil || response.Payload.SchemaID != "" || len(deliveries) > 0 {
		encoded := toolResponse(&pb.ToolInvokeResponse{Content: string(response.Payload.Bytes), Deliveries: deliveries, Terminate: terminate})
		if encoded.Err != nil {
			return encoded
		}
		response.Payload = encoded.Payload
	}
	return response
}

// matchesSnapshot 核对当前提交快照的代次与本次已确认的工具声明。
func (i *invoker) matchesSnapshot(pluginID, generation, name string, route *pb.RouteDescriptor) bool {
	current, routes, ok := i.catalog.router.RouteSnapshot(pluginID)
	return ok && current == generation && proto.Equal(toolRoute(routes, name), route)
}

// checkToolArguments 校验 JSON 对象与工具输入 Schema；公开错误不包含参数原文。
func checkToolArguments(name string, route *pb.RouteDescriptor, arguments string) *pb.ErrorInfo {
	var value any
	if !utf8.ValidString(arguments) || json.Unmarshal([]byte(arguments), &value) != nil {
		return failure(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "tool arguments must be a UTF-8 JSON object").Err
	}
	if _, ok := value.(map[string]any); !ok {
		return failure(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "tool arguments must be a JSON object").Err
	}
	schema := &jsonschema.Schema{}
	if err := json.Unmarshal([]byte(route.GetTool().GetInputSchemaJson()), schema); err != nil {
		return failure(pb.ErrorCode_ERROR_CODE_INTERNAL, "decode tool input schema: "+err.Error()).Err
	}
	resolved, err := schema.Resolve(nil)
	if err != nil {
		return failure(pb.ErrorCode_ERROR_CODE_INTERNAL, "resolve tool input schema: "+err.Error()).Err
	}
	if err := resolved.Validate(value); err != nil {
		// 校验器错误包含参数原值，公开错误与日志只保留声明信息。
		slog.Debug("tool input schema validation failed", "tool", name, "schema_id", route.GetInputSchemaId())
		return failure(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, fmt.Sprintf("invalid tool arguments for %q", name)).Err
	}
	return nil
}

// decodeRequest 校验父附件与载荷契约并解码 request；解码失败时调用方丢弃 request。
func decodeRequest(in *wire.Inbound, request proto.Message) *pb.ErrorInfo {
	if in.ParentCallID == 0 {
		return failure(pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, "tool operation requires an active parent call").Err
	}

	return decodeCatalogRequest(in, request)
}

// decodeCatalogRequest 校验可选父附件与固定服务的 Protobuf 载荷。
func decodeCatalogRequest(in *wire.Inbound, request proto.Message) *pb.ErrorInfo {
	if in.ParentCallID != 0 {
		if parent, ok := router.ParentInvocation(in); !ok || parent == nil {
			return failure(pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, "tool operation requires an active parent call").Err
		}
	}

	if in.Payload.Encoding != pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF || in.Payload.SchemaID != validate.SchemaID(request) || in.Payload.SchemaVersion != schemaVersion {
		return failure(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "unexpected tool request schema").Err
	}
	if err := proto.Unmarshal(in.Payload.Bytes, request); err != nil {
		return failure(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "invalid tool request protobuf: "+err.Error()).Err
	}
	return nil
}

// toolResponse 按固定服务的 Protobuf 契约编码响应；编码失败时只返回错误。
func toolResponse(message proto.Message) wire.Response {
	encoded, err := proto.Marshal(message)
	if err != nil {
		return failure(pb.ErrorCode_ERROR_CODE_INTERNAL, "encode tool response: "+err.Error())
	}
	return wire.Response{Payload: wire.Payload{Encoding: pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF, SchemaID: validate.SchemaID(message), SchemaVersion: schemaVersion, Bytes: encoded}}
}

// contextFailure 将已结束的 context 映射到对应的取消或期限错误。
func contextFailure(ctx context.Context) wire.Response {
	code := pb.ErrorCode_ERROR_CODE_CANCELLED
	if ctx.Err() == context.DeadlineExceeded {
		code = pb.ErrorCode_ERROR_CODE_DEADLINE_EXCEEDED
	}
	return failure(code, ctx.Err().Error())
}
