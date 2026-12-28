// Package debug 提供调试调用的管理入口。
package debug

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/AlonaBot/AlonaBot/contracts/adapterops"
	"github.com/AlonaBot/AlonaBot/contracts/debugapi"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	input "github.com/AlonaBot/AlonaBot/internal/api/internal/request"
	"github.com/AlonaBot/AlonaBot/internal/api/internal/response"
	"github.com/AlonaBot/AlonaBot/internal/core/adapter"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/core/tracing"
	"github.com/AlonaBot/AlonaBot/internal/shared/adminapi"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// Register 注册管理调试的事件注入、操作发现与执行入口。
func (s *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("POST "+adminapi.Prefix+"/debug/events", func(w http.ResponseWriter, r *http.Request) {
		var request debugapi.EventRequest
		if err := response.Decode(r, &request); err != nil {
			response.Respond(w, nil, err)
			return
		}
		event := &pb.Event{}
		if err := protojson.Unmarshal(request.Event, event); err != nil {
			response.Respond(w, nil, problem.Invalid(err.Error()))
			return
		}

		var id [validate.TraceIDLen]byte
		rand.Read(id[:])
		event.SourceEventId = proto.String("debug:" + hex.EncodeToString(id[:]))
		result, err := s.Router.DebugEvent(r.Context(), event)
		response.Respond(w, result, err)
	})

	mux.HandleFunc("GET "+adminapi.Prefix+"/debug/adapters/{instance}/operations", func(w http.ResponseWriter, r *http.Request) {
		_, ops, err := s.debugOperations(r.Context(), r.PathValue("instance"))
		response.Respond(w, ops, err)
	})

	mux.HandleFunc("POST "+adminapi.Prefix+"/debug/adapters/call", func(w http.ResponseWriter, r *http.Request) {
		request, err := decodeDebugCall(r)
		if err != nil {
			response.Respond(w, nil, err)
			return
		}

		result, err := s.debugCall(r.Context(), request)
		response.Respond(w, result, err)
	})
}

// decodeDebugCall 要求在 HTTP 请求中恰好提供一个非空字符串目标，包括拒绝显式传入的多余字段。
func decodeDebugCall(r *http.Request) (debugapi.Call, error) {
	var request struct {
		debugapi.Call
		Instance json.RawMessage `json:"instance"`
		To       json.RawMessage `json:"to"`
	}
	if err := response.Decode(r, &request); err != nil {
		return debugapi.Call{}, err
	}
	if (request.Instance == nil) == (request.To == nil) {
		return debugapi.Call{}, problem.Invalid("provide either instance for an account operation or to for a session operation")
	}

	name, raw, target := "instance", request.Instance, &request.Call.Instance
	if request.To != nil {
		name, raw, target = "to", request.To, &request.Call.To
	}
	if err := json.Unmarshal(raw, target); err != nil {
		return debugapi.Call{}, problem.Invalid(name + ": " + err.Error())
	}
	if *target == "" {
		return debugapi.Call{}, problem.Invalid(name + " must be a non-empty string")
	}
	return request.Call, nil
}

// debugOperations 固定当前 Adapter 实例后读取其操作目录。
func (s *Handler) debugOperations(ctx context.Context, id string) (adapter.Instance, []debugapi.Operation, error) {
	ctx, instance, ok := s.Adapters.Pin(ctx, id)
	if !ok {
		return nil, nil, problem.Precondition("adapter instance is not running")
	}
	catalog, ok := instance.(adapter.OperationCatalog)
	if !ok {
		return nil, nil, problem.Precondition("adapter instance has no SDK operation catalog")
	}
	response, err := catalog.Operations(ctx)
	if err != nil {
		return nil, nil, err
	}
	_, ok = s.Adapters.Resolve(ctx, id)
	if !ok {
		return nil, nil, problem.Precondition("adapter instance changed during discovery")
	}
	result := make([]debugapi.Operation, 0, len(response.Operations))
	for _, op := range response.Operations {
		result = append(result, debugapi.Operation{Name: op.Name, Version: op.Version, Scope: debugapi.ActionScope(strings.TrimPrefix(op.Scope.String(), "ACTION_SCOPE_")), ParamsSchema: json.RawMessage(op.ParamsSchemaJson), ResultSchema: json.RawMessage(op.ResultSchemaJson)})
	}
	return instance, result, nil
}

// debugCall 将调试请求绑定到当前实例及目标，调用既有 Core 服务并保留调试回执。
func (s *Handler) debugCall(ctx context.Context, request debugapi.Call) (debugapi.Result, error) {
	// 1. 从账号或 sid 取得实例，在产生副作用前固定其 Session 并核对操作范围。
	target := &pb.Target{AdapterInstanceId: request.Instance}
	if request.To != "" {
		var err error
		target, err = input.SessionTarget(request.To)
		if err != nil {
			return debugapi.Result{}, err
		}
	}

	instanceID := target.AdapterInstanceId
	ctx, _, pinned := s.Adapters.Pin(ctx, instanceID)
	if !pinned {
		return debugapi.Result{}, problem.Precondition("adapter instance is not running")
	}

	instance, operations, err := s.debugOperations(ctx, instanceID)
	if err != nil {
		return debugapi.Result{}, err
	}
	var operation *debugapi.Operation
	for _, op := range operations {
		if op.Name == request.Name && op.Version == request.Version {
			operation = &op
			break
		}
	}
	if operation == nil {
		return debugapi.Result{}, problem.Invalid("operation name or version is not available")
	}
	if !json.Valid(request.Params) {
		return debugapi.Result{}, problem.Invalid("params must contain one JSON value")
	}

	if operation.Scope == debugapi.ScopeChat && request.To == "" {
		return debugapi.Result{}, problem.Invalid("session operation requires to with a session string")
	}
	if operation.Scope == debugapi.ScopeAccount && request.To != "" {
		return debugapi.Result{}, problem.Invalid("account operation requires instance")
	}
	target.AdapterId, target.AccountId = instance.AdapterID(), instance.AccountID()

	// 2. 管理认证授予本次目标；沿用业务服务的会话禁止、Hook 和媒体授权。
	ctx = tracing.RootContext(ctx)
	caller := router.NewCaller(router.DebugCallerID, "")
	invocation := &router.Invocation{PluginID: caller.PluginID, DefaultTarget: target, Event: &pb.Event{AdapterInstanceId: proto.String(instanceID)}}
	release := invocation.Begin()
	defer release()
	if s.DebugRelease != nil {
		defer s.DebugRelease(caller)
	}
	var response wire.Response
	var output proto.Message = &pb.ActionResponse{}
	standard, ok := adapterops.Find(request.Name)
	if ok {
		response, output, err = s.callStandardDebugOperation(ctx, request.Params, standard, instance, caller, invocation)
		if err != nil {
			return debugapi.Result{}, err
		}
	} else {
		p := &pb.ActionRequest{Name: request.Name, Version: request.Version, ParamsJson: string(request.Params)}
		if operation.Scope == debugapi.ScopeChat {
			p.To = target
		} else {
			p.AdapterInstanceId = instanceID
		}
		if s.DebugCall == nil {
			return debugapi.Result{}, problem.Precondition("debug call service is unavailable")
		}
		response = s.DebugCall(ctx, caller, &wire.Inbound{Target: wire.ServiceAction, Payload: debugPayload(p), ParentAttach: invocation})
	}

	// 3. 分别编码结果和错误，保留平台部分成功的回执与同一 trace。
	return encodeDebugResult(ctx, response, output)
}

// callStandardDebugOperation 调用已发现的标准操作，返回平台回执及与操作匹配的解码对象。
// 参数解析或服务检查失败时返回入口错误，已执行操作的平台错误留在回执里。
func (s *Handler) callStandardDebugOperation(
	ctx context.Context,
	parameters json.RawMessage,
	standard adapterops.Operation,
	instance adapter.Instance,
	caller router.Caller,
	invocation *router.Invocation,
) (wire.Response, proto.Message, error) {
	// 1. 解码标准操作参数并保留结果类型。实例、代次与目标由管理入口绑定，拒绝参数覆盖。
	params := standard.Request()
	output := standard.Response()
	if err := protojson.Unmarshal(parameters, params); err != nil {
		return wire.Response{}, nil, problem.Invalid(err.Error())
	}

	fields := params.ProtoReflect().Descriptor().Fields()
	for _, name := range []string{"instance_id", "instance_generation", "target"} {
		if f := fields.ByName(protoreflect.Name(name)); f != nil && params.ProtoReflect().Has(f) {
			return wire.Response{}, nil, problem.Invalid("instance, generation and target are bound by Core")
		}
	}

	// 2. 将标准操作转到平台服务或实例回调，使用调用方已绑定的目标与 trace。
	target := invocation.DefaultTarget
	var response wire.Response
	var service string
	var message proto.Message
	switch p := params.(type) {
	case *pb.AdapterSendRequest:
		service = wire.ServiceSend
		message = &pb.SendRequest{To: target, Chain: p.Chain}
		if standard.RPC == wire.ServiceAdapterCheckMessage {
			service = wire.ServiceAdapterCheckMessage
			message = &pb.AdapterSendRequest{Target: target, Chain: p.Chain}
		}
	case *pb.AdapterEditRequest:
		service = wire.ServiceEdit
		message = &pb.EditRequest{To: target, PlatformMessageId: p.PlatformMessageId, Chain: p.Chain}
	case *pb.AdapterDeleteRequest:
		service = wire.ServiceDelete
		message = &pb.DeleteRequest{To: target, PlatformMessageIds: p.PlatformMessageIds}
	case *pb.AdapterReadNodesRequest:
		service = wire.ServiceReadNodes
		message = &pb.ReadNodesRequest{To: target, Segment: p.Segment}
	case *pb.CommandMenuRequest:
		p.InstanceId = invocation.Event.GetAdapterInstanceId()
		response = s.Router.DebugCommandMenu(ctx, instance, p)
	case *pb.AdapterCommandsSyncRequest:
		sync, ok := instance.(adapter.CommandSynchronizer)
		if !ok {
			return wire.Response{}, nil, problem.Precondition("command synchronizer is unavailable")
		}
		response.Err = sync.SyncCommands(ctx, p.Commands)
		response.Payload = debugPayload(&pb.AdapterCommandsSyncResponse{})
	case *pb.AdapterMediaReadRequest:
		if s.DebugMedia == nil {
			return wire.Response{}, nil, problem.Precondition("debug media service is unavailable")
		}
		response = s.DebugMedia(ctx, caller, instance, p)
	}

	if message != nil {
		if s.DebugCall == nil {
			return wire.Response{}, nil, problem.Precondition("debug call service is unavailable")
		}
		response = s.DebugCall(ctx, caller, &wire.Inbound{Target: service, Payload: debugPayload(message), ParentAttach: invocation})
	}
	return response, output, nil
}

// encodeDebugResult 将已有载荷和平台错误写入同一调试回执，编码失败时返回已有字段。
func encodeDebugResult(ctx context.Context, response wire.Response, output proto.Message) (debugapi.Result, error) {
	result := debugapi.Result{TraceID: wire.TraceID(ctx)}
	if response.Payload.SchemaID != "" {
		if err := proto.Unmarshal(response.Payload.Bytes, output); err != nil {
			return result, err
		}
		raw, err := protojson.Marshal(output)
		if err != nil {
			return result, err
		}
		result.Payload = raw
		if action, ok := output.(*pb.ActionResponse); ok && action.ResultJson != "" {
			result.Payload = json.RawMessage(action.ResultJson)
		}
	}

	if response.Err != nil {
		response.Err = proto.CloneOf(response.Err)
		response.Err.TraceId = wire.TraceBytes(ctx)
		raw, err := protojson.Marshal(response.Err)
		if err != nil {
			return result, err
		}
		result.Error = &debugapi.Error{Code: strings.TrimPrefix(response.Err.Code.String(), "ERROR_CODE_"), Message: response.Err.SafeMessage, Details: raw}
	}
	return result, nil
}

// debugPayload 将内部调试请求编码成带 Schema 标识的 Protobuf 载荷。
func debugPayload(message proto.Message) wire.Payload {
	encoded, _ := proto.Marshal(message)
	return wire.Payload{Encoding: pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF, SchemaID: validate.SchemaID(message), SchemaVersion: 1, Bytes: encoded}
}
