// Package rpc declares, discovers and calls typed services.
//
// [Method] supports JSON and Protobuf. [Stream] delivers acknowledged JSON deltas.
// Register handlers with Plugin.RPC and Plugin.RPCStream.
package rpc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	internaldecl "github.com/AlonaBot/AlonaBot/sdk/internal/declaration"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
	"google.golang.org/protobuf/proto"
)

// Access 指定服务允许的直接调用方。
type Access int

const (
	// AccessPrivate 只允许 Core 和本插件调用，作为默认访问规则。
	AccessPrivate Access = Access(registry.AccessPrivate)
	// AccessAllowlist 允许 Core、本插件和明确列出的插件调用。
	AccessAllowlist Access = Access(registry.AccessAllowlist)
	// AccessPublic 允许已激活的插件调用。
	AccessPublic Access = Access(registry.AccessPublic)
)

// Method binds an RPC target to its input and output types. The zero value is invalid.
type Method[In, Out any] internaldecl.Method[In, Out]

// JSON 声明 JSON 服务；调用使用完整目标，服务端可用 /name 绑定本插件身份，Schema 由生成器提供。
func JSON[In, Out any](target string) Method[In, Out] {
	return Method[In, Out](internaldecl.NewMethod[In, Out](target, pb.PayloadEncoding_PAYLOAD_ENCODING_JSON))
}

// Proto 声明 Protobuf 方法，Schema 版本固定为 1；调用支持 Core 固定目标。
func Proto[In, Out proto.Message](target string) Method[In, Out] {
	return Method[In, Out](internaldecl.NewMethod[In, Out](target, pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF))
}

// Call 调用声明的方法并保留与错误同帧的有效结果。
// Handler 传入 RPCContext 或其 Context() 关联父请求；后台工作使用独立 context。
func (s Method[In, Out]) Call(ctx context.Context, in In) (Out, error) {
	var zero Out
	method := internaldecl.Method[In, Out](s)
	if method.Target() == "" || method.Encoding() == pb.PayloadEncoding_PAYLOAD_ENCODING_UNSPECIFIED {
		return zero, errcode.InvalidArgument.Errorf("invalid service declaration %q", method.Target())
	}
	if _, err := registry.ActiveParent(ctx); err != nil {
		return zero, err
	}

	if method.Encoding() == pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF {
		if err := registry.CheckProtoTypes[In, Out](); err != nil {
			return zero, err
		}
		return registry.CallProto[In, Out](ctx, method.Target(), in, false)
	}
	session, err := registry.Session(ctx)
	if err != nil {
		return zero, err
	}
	return s.callJSON(ctx, session, in, "")
}

// callJSON 在指定 Session 校验并交换 JSON 载荷；streamID 非空时经流式固定端点转发。
func (s Method[In, Out]) callJSON(ctx context.Context, session *wire.Session, in In, streamID string) (Out, error) {
	// 1. 解析当前 Session 的类型身份和校验器。
	var out Out
	declaredTarget := internaldecl.Method[In, Out](s).Target()
	inputID, inputVersion, err := registry.JSONType[In]()
	if err != nil {
		return out, err
	}
	outputID, outputVersion, err := registry.JSONType[Out]()
	if err != nil {
		return out, err
	}
	_, entry, schemas := registry.Runtime(ctx)
	inputID = registry.SchemaID(schemas, entry, inputID)
	outputID = registry.SchemaID(schemas, entry, outputID)
	inputSchema, err := registry.ResolveSchema(schemas, inputID)
	if err != nil {
		return out, err
	}
	outputSchema, err := registry.ResolveSchema(schemas, outputID)
	if err != nil {
		return out, err
	}

	// 2. 只发送符合输入契约的载荷；流式模式附带接收 ID。
	encoded, err := json.Marshal(in)
	if err != nil {
		return out, errors.Join(errcode.InvalidArgument.New("encode service input"), err)
	}
	if err := registry.ValidateJSON(inputSchema, encoded); err != nil {
		// 校验器错误包含载荷原值，公开错误与日志只保留声明信息。
		registry.Logger(ctx).DebugContext(ctx, fmt.Sprintf("Input for service %s does not match schema %s", declaredTarget, inputID), "target", declaredTarget, "schema_id", inputID)
		return out, errcode.InvalidArgument.Errorf("invalid service input for %q", declaredTarget)
	}
	target := declaredTarget
	payload := wire.Payload{Encoding: pb.PayloadEncoding_PAYLOAD_ENCODING_JSON, SchemaID: inputID, SchemaVersion: inputVersion, Bytes: encoded}
	if streamID != "" {
		request := &pb.ServiceStreamCallRequest{Target: target, StreamId: streamID, Encoding: payload.Encoding, SchemaId: inputID, SchemaVersion: inputVersion, Payload: encoded}
		payload, err = registry.EncodeProtoPayload(request)
		if err != nil {
			return out, err
		}
		target = wire.ServiceStreamCall
	}

	// 3. 独立校验终态载荷，保留同时返回的远端错误。
	response, callErr := registry.Call(ctx, session, target, payload)
	if response.SchemaID == "" {
		return out, callErr
	}
	if response.Encoding != pb.PayloadEncoding_PAYLOAD_ENCODING_JSON || response.SchemaID != outputID || response.SchemaVersion != outputVersion {
		return out, errors.Join(callErr, errcode.Internal.New("expected JSON service output"))
	}
	if err := registry.ValidateJSON(outputSchema, response.Bytes); err != nil {
		registry.Logger(ctx).DebugContext(ctx, fmt.Sprintf("Output from service %s does not match schema %s", declaredTarget, outputID), "target", declaredTarget, "schema_id", outputID)
		return out, errors.Join(callErr, errcode.Internal.Errorf("invalid service output for %q", declaredTarget))
	}
	if err := json.Unmarshal(response.Bytes, &out); err != nil {
		var zero Out
		return zero, errors.Join(callErr, errcode.Internal.New("decode service output"), err)
	}
	return out, callErr
}
