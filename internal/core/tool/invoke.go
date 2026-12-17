package tool

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/adapter"
	"github.com/AlonaBot/AlonaBot/internal/core/buttons"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"github.com/google/jsonschema-go/jsonschema"
	"google.golang.org/protobuf/proto"
)

// InvokeOptions 提供工具转发与 Core 直接确认所需的装配依赖。
type InvokeOptions struct {
	Dispatch func(ctx context.Context, caller, destination router.Caller, in *wire.Inbound, route *pb.RouteDescriptor, arguments []byte) wire.Response
	// EnsureActive 按参数字节数占用唤醒预算，并返回请求结束时的释放函数。
	EnsureActive func(context.Context, string, int64) (func(), error)
	Adapters     *adapter.Registry
	Buttons      *buttons.Service
	// CheckSessionAccess 在发送和点击确认时复查会话，不代替动作目标准入。
	CheckSessionAccess func(context.Context, *pb.Target) *pb.ErrorInfo
	ConfirmTimeout     time.Duration // 确认等待上限，同时受父调用期限约束。
	DefaultLocale      func() string // 每次确认读取当前 Core 设置
}

// RegisterInvoke 在服务发布前注册工具调用与操作确认，并接入确认按钮的点击处理。
// 普通工具与平台动作共用一个等待表，使按钮权限、父调用取消与期限无需另建一套。
func (c *Catalog) RegisterInvoke(m *router.Mux, opt InvokeOptions) {
	i := &invoker{catalog: c, options: opt, pending: make(map[string]*confirmation)}
	opt.Buttons.OnConfirm(i.clicked)
	c.confirmAction = i.confirmation
	m.HandleResult(wire.ServiceToolInvoke, i.invoke)
	m.Handle(wire.ServiceToolConfirm, i.confirm)
}

// invoke 对可信父调用执行已通过工具访问、策略和参数校验的请求；在线提供方只允许原 Session 和原路由，休眠提供方只允许唤醒后的同代次同路由。
func (i *invoker) invoke(ctx context.Context, caller router.Caller, in *wire.Inbound) (result router.ServiceResult) {
	defer func() {
		if ctx.Err() != nil && result.Payload.SchemaID == "" {
			result.Response = contextFailure(ctx)
		}
	}()

	// 1. 解码请求并定位工具声明，固定在线绑定或可唤醒的提交快照。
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

	// 2. 校验工具可见性；不向无访问权的调用方透露工具存在。
	spec := route.GetTool()
	allowed, err := i.catalog.accessible(ctx, spec, caller.PluginID, pluginID)
	if err != nil {
		return router.ServiceResult{Response: failure(pb.ErrorCode_ERROR_CODE_INTERNAL, "resolve tool access: "+err.Error())}
	}
	if !allowed {
		return router.ServiceResult{Response: failure(pb.ErrorCode_ERROR_CODE_NOT_FOUND, "tool not found"), AccessHidden: true}
	}

	// 3. 把已固定的工具交给本次授权与执行，为结果保留原路由 ID。
	located := locatedTool{route: route, destination: destination, generation: generation, pluginID: pluginID, name: name}
	response := i.invokeAccessible(ctx, caller, in, request, located)
	return router.ServiceResult{Response: response, Name: route.GetRouteId()}
}

// locatedTool 固定一次定位取得的工具声明与在线绑定或待唤醒代次。
type locatedTool struct {
	route       *pb.RouteDescriptor
	destination router.Caller // 已在线时固定原会话；唤醒后由 generation 约束重新定位。
	generation  string        // 待唤醒工具所属的已提交代次；在线绑定不走唤醒。
	pluginID    string
	name        string
}

// invokeAccessible 按已定位工具的策略校验参数、确认并执行。
func (i *invoker) invokeAccessible(ctx context.Context, caller router.Caller, in *wire.Inbound, request *pb.ToolInvokeRequest, located locatedTool) wire.Response {
	route, destination := located.route, located.destination
	spec := route.GetTool()

	// 1. 从可信父调用读取生效 Profile 与工具策略；拒绝时不校验参数或唤醒提供方。
	view, err := i.catalog.profileSnapshot(ctx, in)
	if err != nil {
		return failure(pb.ErrorCode_ERROR_CODE_INTERNAL, "read profile policies: "+err.Error())
	}
	policy, err := view.effective(located.pluginID, located.name, false, spec.GetDefaultPolicy(), func() (pb.ToolPolicy, error) {
		return i.catalog.store.Policy.GetTool(ctx, located.pluginID, located.name)
	})
	if err != nil {
		return failure(pb.ErrorCode_ERROR_CODE_INTERNAL, "read tool policy: "+err.Error())
	}
	if policy == pb.ToolPolicy_TOOL_POLICY_DENY {
		return failure(pb.ErrorCode_ERROR_CODE_PERMISSION_DENIED, "tool policy denies invocation")
	}

	// 2. 校验参数及发起者权限；Schema 检查使用副本，确认和转发保留参数原文。
	arguments := request.GetArgumentsJson()
	if safe := checkToolArguments(request.GetName(), route, arguments); safe != nil {
		return wire.Response{Err: safe}
	}

	parent, _ := router.ParentInvocation(in)
	if !router.HasRequiredPermission(route.GetRequiredPermissions(), parent.Event.GetActor().GetPermissions()) {
		return failure(pb.ErrorCode_ERROR_CODE_PERMISSION_DENIED, "tool permission denied")
	}

	// 3. 策略快照只约束本次调用；确认等待继承父调用的取消与期限。
	var decision *pb.ErrorInfo
	if policy == pb.ToolPolicy_TOOL_POLICY_CONFIRM {
		var decided bool
		decided, decision = i.confirmation(ctx, caller, parent, request.GetName(), arguments, true)
		if !decided {
			return wire.Response{Err: decision}
		}
	}
	if ctx.Err() != nil {
		return contextFailure(ctx)
	}

	// 4. 复核原调用方与提供方。确认通过后才允许唤醒，在线提供方仍绑定原 Session。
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

	// 5. Broker 登记调用时再次核对两个 Session，保留部分结果与原错误。
	response := i.options.Dispatch(ctx, caller, destination, in, route, []byte(arguments))
	if response.Err == nil || response.Payload.SchemaID != "" {
		encoded := toolResponse(&pb.ToolInvokeResponse{ResultJson: string(response.Payload.Bytes)})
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
