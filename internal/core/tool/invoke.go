package tool

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"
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
	Dispatch           func(ctx context.Context, caller, destination router.Caller, in *wire.Inbound, route *pb.RouteDescriptor, arguments []byte) wire.Response
	Adapters           *adapter.Registry
	Buttons            *buttons.Service
	CheckSessionAccess func(context.Context, *pb.Target) *pb.ErrorInfo
	ConfirmTimeout     time.Duration
	DefaultLocale      func() string // 每次确认读取当前 Core 设置
}

// RegisterInvoke 注册工具调用与操作确认，并接入确认按钮的点击处理。
func (c *Catalog) RegisterInvoke(m *router.Mux, opt InvokeOptions) {
	i := &invoker{catalog: c, options: opt, pending: make(map[string]*confirmation)}
	opt.Buttons.OnConfirm(i.clicked)
	m.Handle(wire.ServiceToolInvoke, i.invoke)
	m.Handle(wire.ServiceToolConfirm, i.confirm)
}

// invoke 对可信父调用执行已通过工具访问、策略和参数校验的请求；确认后只允许原 Session 和原路由。
func (i *invoker) invoke(ctx context.Context, caller router.Caller, in *wire.Inbound) (result wire.Response) {
	defer func() {
		if ctx.Err() != nil && result.Payload.SchemaID == "" {
			result = contextFailure(ctx)
		}
	}()

	// 1. 从同一次 Attach 捕获提供方身份及冻结声明，再读取本次调用的策略。
	request := &pb.ToolInvokeRequest{}
	if err := decodeRequest(in, request); err != nil {
		return wire.Response{Err: err}
	}
	parent := in.ParentAttach.(*router.Invocation)
	pluginID, name, _ := strings.Cut(request.GetName(), "/")
	plugin, destination, ok := i.catalog.router.PluginSession(pluginID)
	if !ok || !plugin.Activated() {
		return failure(pb.ErrorCode_ERROR_CODE_NOT_FOUND, "tool not found")
	}
	route := toolRoute(plugin, name)
	if route == nil {
		return failure(pb.ErrorCode_ERROR_CODE_NOT_FOUND, "tool not found")
	}
	spec := route.GetTool()
	allowed, err := i.catalog.accessible(ctx, spec, caller.PluginID, pluginID)
	if err != nil {
		return failure(pb.ErrorCode_ERROR_CODE_INTERNAL, "resolve tool access: "+err.Error())
	}
	if !allowed {
		return failure(pb.ErrorCode_ERROR_CODE_NOT_FOUND, "tool not found")
	}
	view, err := i.catalog.profileSnapshot(ctx, in)
	if err != nil {
		return failure(pb.ErrorCode_ERROR_CODE_INTERNAL, "read profile policies: "+err.Error())
	}
	policy, err := view.effective(pluginID, name, false, spec.GetDefaultPolicy(), func() (pb.ToolPolicy, error) {
		return i.catalog.store.GetToolPolicy(ctx, pluginID, name)
	})
	if err != nil {
		return failure(pb.ErrorCode_ERROR_CODE_INTERNAL, "read tool policy: "+err.Error())
	}
	if policy == pb.ToolPolicy_TOOL_POLICY_DENY {
		return failure(pb.ErrorCode_ERROR_CODE_PERMISSION_DENIED, "tool policy denies invocation")
	}

	// 2. 校验副本供 Schema 使用；转发和确认始终保留实际参数原文。
	arguments := request.GetArgumentsJson()
	if safe := checkToolArguments(ctx, request.GetName(), route, arguments); safe != nil {
		return wire.Response{Err: safe}
	}

	permitted := len(route.GetRequiredPermissions()) == 0
	for _, required := range route.GetRequiredPermissions() {
		permitted = permitted || slices.Contains(parent.Event.GetActor().GetPermissions(), required)
	}
	if !permitted {
		return failure(pb.ErrorCode_ERROR_CODE_PERMISSION_DENIED, "tool permission denied")
	}

	// 3. 策略快照只约束本次调用；确认等待继承父调用的取消与期限。
	var decision *pb.ErrorInfo
	if policy == pb.ToolPolicy_TOOL_POLICY_CONFIRM {
		var decided bool
		decided, decision = i.ask(ctx, caller, parent, request.GetName(), arguments, true)
		if !decided {
			return wire.Response{Err: decision}
		}
	}
	if ctx.Err() != nil {
		return contextFailure(ctx)
	}

	// 4. 复核原绑定后才返回点击结果；Broker 在登记派发时再次复核两个 Session。
	if source, current := i.catalog.router.PluginFor(caller); !current || !source.Activated() {
		return failure(pb.ErrorCode_ERROR_CODE_CANCELLED, "caller session is no longer active")
	}
	current, ok := i.catalog.router.PluginFor(destination)
	if !ok || !current.Activated() || !proto.Equal(toolRoute(current, name), route) {
		return failure(pb.ErrorCode_ERROR_CODE_UNAVAILABLE, "tool route or session changed before dispatch")
	}
	if decision != nil {
		return wire.Response{Err: decision}
	}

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

// checkToolArguments 校验 JSON 对象与工具输入 Schema；公开错误不包含参数原文。
func checkToolArguments(ctx context.Context, name string, route *pb.RouteDescriptor, arguments string) *pb.ErrorInfo {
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
		slog.DebugContext(ctx, "tool input schema validation failed", "tool", name, "schema_id", route.GetInputSchemaId())
		return failure(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, fmt.Sprintf("invalid tool arguments for %q", name)).Err
	}
	return nil
}

// decodeRequest 校验父附件与载荷契约并解码 request；解码失败时调用方丢弃 request。
func decodeRequest(in *wire.Inbound, request proto.Message) *pb.ErrorInfo {
	if parent, ok := in.ParentAttach.(*router.Invocation); in.ParentCallID == 0 || !ok || parent == nil {
		return failure(pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, "tool operation requires an active parent call").Err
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
