package broker

import (
	"context"
	"fmt"
	"log/slog"
	"slices"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
	"google.golang.org/protobuf/proto"
)

// DispatchTool 将已获准的工具调用发给 destination 绑定的原 Session，不唤醒或替换实例。
// in 必须携带可信父调用；有效的业务结果与原业务错误可同帧返回。
// 工具失败时保留发送回执，仅成功时转交结束请求。
func (b *Broker) DispatchTool(ctx context.Context, caller, destination router.Caller, in *wire.Inbound, route *pb.RouteDescriptor, arguments []byte) (wire.Response, []*pb.SendResult, bool) {
	parent, _ := router.ParentInvocation(in) // 工具入口已拒绝缺少父调用的请求。
	invocation := &router.Invocation{
		CheckingToolVisibility: parent.CheckingToolVisibility,
		PluginID:               destination.PluginID, RouteID: route.GetRouteId(), Event: parent.Event, DefaultTarget: parent.DefaultTarget,
		ProfileID: parent.ProfileID, Scopes: slices.Clone(parent.Scopes), SendForbidden: parent.SendForbidden,
		Chain: slices.Clone(parent.Chain), Depth: parent.Depth + 1, Root: parent.Root,
	}
	invocation.ToolCall = router.NewToolCall(parent, invocation)
	response := withErrorTrace(ctx, b.dispatchTool(ctx, caller, destination, in, route, arguments, parent, invocation))
	deliveries, terminate := invocation.ToolCall.Close(response.Err == nil)
	return response, deliveries, terminate
}

// dispatchTool 复核原 Session 并执行工具调用，保留有效回执和业务错误。
func (b *Broker) dispatchTool(ctx context.Context, caller, destination router.Caller, in *wire.Inbound, route *pb.RouteDescriptor, arguments []byte, parent, invocation *router.Invocation) wire.Response {
	// 1. 检查调用链并构造可信工具请求。
	if caller.PluginID != destination.PluginID {
		invocation.Chain = append(invocation.Chain, caller.PluginID)
	}
	if !route.GetTool().GetReentrant() && slices.Contains(invocation.Chain, destination.PluginID) {
		return failure(pb.ErrorCode_ERROR_CODE_CALL_CYCLE, "tool call chain contains target plugin")
	}
	if invocation.Depth > b.maxDepth {
		return failure(pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, "tool call chain exceeds maximum depth")
	}
	trusted := &pb.InvocationContext{
		Actor: parent.Event.GetActor(), DefaultTarget: invocation.DefaultTarget, ChatType: parent.Event.GetChatType(),
		PluginChain: invocation.Chain, Scopes: invocation.Scopes, SendForbidden: invocation.SendForbidden,
	}
	if invocation.ProfileID != "default" {
		trusted.ProfileId = invocation.ProfileID
	}
	trusted.ConfigPresetId = b.router.PresetForProfile(ctx, destination.PluginID, invocation.ProfileID)
	request := &pb.ToolInvocation{
		RouteId: route.GetRouteId(), Context: trusted, SchemaId: route.GetInputSchemaId(), SchemaVersion: route.GetInputSchemaVersion(),
		ArgumentsJson: arguments, CallerPluginId: caller.PluginID,
	}
	encoded, err := proto.Marshal(request)
	if err != nil {
		slog.Error(fmt.Sprintf("Failed to encode tool route %s invocation for component %s: %v", route.GetRouteId(), destination.PluginID, err),
			"plugin_id", destination.PluginID, "route_id", route.GetRouteId(), "error", err)
		return failure(pb.ErrorCode_ERROR_CODE_INTERNAL, "encode tool invocation failed")
	}

	// 2. 确保绑定仍有效，登记取消关联，使用原实例 Call 的活动租约与 Session 预算。
	if err := ctx.Err(); err != nil {
		return wire.Response{Err: contextError(err)}
	}
	plugin, ok := b.router.PluginFor(destination)
	if !ok {
		return failure(pb.ErrorCode_ERROR_CODE_UNAVAILABLE, "target session is no longer active")
	}
	dispatchCtx, finish, rejected := b.beginCall(ctx, plugin, invocation, callOrigin{caller: caller, callID: in.CallID, target: destination})
	if rejected != nil {
		return wire.Response{Err: rejected}
	}
	defer finish()
	response, err := plugin.Call(dispatchCtx, wire.Request{
		Target: request.RouteId, Deadline: in.Deadline, Attach: invocation,
		Payload: wire.Payload{Encoding: pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF, SchemaID: validate.SchemaID(request), SchemaVersion: invocationSchemaVersion, Bytes: encoded},
	})

	// 3. 成功与部分结果都须符合输出声明；公开错误保留业务码与安全消息。
	if err != nil && response.RawErrorCode == pb.ErrorCode_ERROR_CODE_UNSPECIFIED {
		if err := ctx.Err(); err != nil {
			return wire.Response{Err: contextError(err)}
		}
		if _, current := b.router.PluginFor(destination); !current || !plugin.Activated() {
			return failure(pb.ErrorCode_ERROR_CODE_UNAVAILABLE, "target session is no longer active")
		}
		if response.Err == nil {
			message := err.Error()
			if safe, ok := err.(*wire.CallError); ok {
				message = safe.ErrorInfo.GetSafeMessage()
			}
			response.Err = &pb.ErrorInfo{Code: wire.CodeOf(err), SafeMessage: message}
		}
	}
	out := response.Payload
	if response.Err == nil || out.SchemaID != "" {
		if out.Encoding != pb.PayloadEncoding_PAYLOAD_ENCODING_JSON || out.SchemaID != route.GetOutputSchemaId() || out.SchemaVersion != route.GetOutputSchemaVersion() || !validJSON(out.Bytes) {
			return failure(pb.ErrorCode_ERROR_CODE_INTERNAL, "tool output does not match registered encoding or schema")
		}
	}
	if response.Err != nil {
		code := validate.PublicCode(response.Err.GetCode())
		message := response.Err.GetSafeMessage()
		if code == pb.ErrorCode_ERROR_CODE_INTERNAL {
			slog.Error(fmt.Sprintf("Tool route %s invocation for component %s failed: %s", route.GetRouteId(), destination.PluginID, message),
				"plugin_id", destination.PluginID, "route_id", route.GetRouteId(), "error", message)
			if response.RawErrorCode == pb.ErrorCode_ERROR_CODE_UNSPECIFIED {
				message = "tool call failed"
			}
		}
		response.Err = &pb.ErrorInfo{Code: code, SafeMessage: message}
	}
	return response
}
