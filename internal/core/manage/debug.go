package manage

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/AlonaBot/AlonaBot/contracts/adapterops"
	"github.com/AlonaBot/AlonaBot/contracts/debugapi"
	"github.com/AlonaBot/AlonaBot/contracts/message"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/adapter"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

const debugTraceBytes = 16

// debugRoutes 注册管理调试的事件注入、操作发现与执行入口。
func (s *Service) debugRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/v2/debug/events", func(w http.ResponseWriter, r *http.Request) {
		var request debugapi.EventRequest
		if err := decode(r, &request); err != nil {
			respond(w, nil, err)
			return
		}
		event := &pb.Event{}
		if err := protojson.Unmarshal(request.Event, event); err != nil {
			respond(w, nil, invalid(err.Error()))
			return
		}
		if s.opt.DebugEvent == nil {
			respond(w, nil, precondition("debug event service is unavailable"))
			return
		}

		id := make([]byte, debugTraceBytes)
		rand.Read(id)
		event.SourceEventId = proto.String("debug:" + hex.EncodeToString(id))
		result, err := s.opt.DebugEvent(r.Context(), event)
		respond(w, result, err)
	})

	mux.HandleFunc("GET /api/v2/debug/adapters/{instance}/operations", func(w http.ResponseWriter, r *http.Request) {
		_, ops, err := s.debugOperations(r.Context(), r.PathValue("instance"))
		respond(w, ops, err)
	})

	mux.HandleFunc("POST /api/v2/debug/adapters/call", func(w http.ResponseWriter, r *http.Request) {
		request, err := decodeDebugCall(r)
		if err != nil {
			respond(w, nil, err)
			return
		}

		result, err := s.debugCall(r.Context(), request)
		respond(w, result, err)
	})
}

// decodeDebugCall 要求在 HTTP 请求中恰好提供一个非空字符串目标，包括拒绝显式传入的多余字段。
func decodeDebugCall(r *http.Request) (debugapi.Call, error) {
	var request struct {
		debugapi.Call
		Instance json.RawMessage `json:"instance"`
		To       json.RawMessage `json:"to"`
	}
	if err := decode(r, &request); err != nil {
		return debugapi.Call{}, err
	}
	if (request.Instance == nil) == (request.To == nil) {
		return debugapi.Call{}, invalid("provide either instance for an account operation or to for a session operation")
	}

	name, raw, target := "instance", request.Instance, &request.Call.Instance
	if request.To != nil {
		name, raw, target = "to", request.To, &request.Call.To
	}
	if err := json.Unmarshal(raw, target); err != nil {
		return debugapi.Call{}, invalid(name + ": " + err.Error())
	}
	if *target == "" {
		return debugapi.Call{}, invalid(name + " must be a non-empty string")
	}
	return request.Call, nil
}

// sessionTarget 将管理入口的 sid 转为结构化聊天目标；平台和账号由目标实例绑定。
func sessionTarget(session string) (*pb.Target, error) {
	instance, _, chatID, threadID, err := message.ParseSID(session)
	if err != nil {
		return nil, invalid(err.Error())
	}
	_, rest, _ := strings.Cut(session, ":")
	chatType, _, _ := strings.Cut(rest, ":")
	target := &pb.Target{AdapterInstanceId: instance, ChatId: chatType + ":" + chatID}
	if threadID != "" {
		target.ThreadId = proto.String(threadID)
	}
	return target, nil
}

// debugOperations 固定当前 Adapter 实例后读取其操作目录。
func (s *Service) debugOperations(ctx context.Context, id string) (adapter.Instance, []debugapi.Operation, error) {
	ctx, instance, ok := s.opt.Adapters.Pin(ctx, id)
	if !ok {
		return nil, nil, precondition("adapter instance is not running")
	}
	catalog, ok := instance.(adapter.OperationCatalog)
	if !ok {
		return nil, nil, precondition("adapter instance has no SDK operation catalog")
	}
	response, err := catalog.Operations(ctx)
	if err != nil {
		return nil, nil, err
	}
	_, ok = s.opt.Adapters.Resolve(ctx, id)
	if !ok {
		return nil, nil, precondition("adapter instance changed during discovery")
	}
	result := make([]debugapi.Operation, 0, len(response.Operations))
	for _, op := range response.Operations {
		result = append(result, debugapi.Operation{Name: op.Name, Version: op.Version, Scope: debugapi.ActionScope(strings.TrimPrefix(op.Scope.String(), "ACTION_SCOPE_")), ParamsSchema: json.RawMessage(op.ParamsSchemaJson), ResultSchema: json.RawMessage(op.ResultSchemaJson)})
	}
	return instance, result, nil
}

// debugCall 将调试请求绑定到当前实例及目标，调用既有 Core 服务并保留调试回执。
func (s *Service) debugCall(ctx context.Context, request debugapi.Call) (debugapi.Result, error) {
	// 1. 从账号或 sid 取得实例，在产生副作用前固定其 Session 并核对操作范围。
	target := &pb.Target{AdapterInstanceId: request.Instance}
	if request.To != "" {
		var err error
		target, err = sessionTarget(request.To)
		if err != nil {
			return debugapi.Result{}, err
		}
	}

	instanceID := target.AdapterInstanceId
	ctx, _, pinned := s.opt.Adapters.Pin(ctx, instanceID)
	if !pinned {
		return debugapi.Result{}, precondition("adapter instance is not running")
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
		return debugapi.Result{}, invalid("operation name or version is not available")
	}
	if !json.Valid(request.Params) {
		return debugapi.Result{}, invalid("params must contain one JSON value")
	}

	if operation.Scope == debugapi.ScopeChat && request.To == "" {
		return debugapi.Result{}, invalid("session operation requires to with a session string")
	}
	if operation.Scope == debugapi.ScopeAccount && request.To != "" {
		return debugapi.Result{}, invalid("account operation requires instance")
	}
	target.AdapterId, target.AccountId = instance.AdapterID(), instance.AccountID()

	// 2. 管理认证授予本次目标；沿用业务服务的会话禁止、Hook 和媒体授权。
	trace := make([]byte, debugTraceBytes)
	rand.Read(trace)
	ctx = wire.WithTraceID(ctx, trace)
	caller := router.NewCaller(router.DebugCallerID, "")
	invocation := &router.Invocation{PluginID: caller.PluginID, DefaultTarget: target, Event: &pb.Event{AdapterInstanceId: proto.String(instanceID)}, TraceID: trace}
	release := invocation.Begin()
	defer release()
	if s.opt.DebugRelease != nil {
		defer s.opt.DebugRelease(caller)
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
		if s.opt.DebugCall == nil {
			return debugapi.Result{}, precondition("debug call service is unavailable")
		}
		response = s.opt.DebugCall(ctx, caller, &wire.Inbound{Target: wire.ServiceAction, Payload: debugPayload(p), TraceID: trace, ParentAttach: invocation})
	}

	// 3. 分别编码结果和错误，保留平台部分成功的回执与同一 trace。
	return encodeDebugResult(trace, response, output)
}

// callStandardDebugOperation 调用已发现的标准操作，返回平台回执及与操作匹配的解码对象。
// 参数解析或服务检查失败时返回入口错误，已执行操作的平台错误留在回执里。
func (s *Service) callStandardDebugOperation(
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
		return wire.Response{}, nil, invalid(err.Error())
	}

	fields := params.ProtoReflect().Descriptor().Fields()
	for _, name := range []string{"instance_id", "instance_generation", "target"} {
		if f := fields.ByName(protoreflect.Name(name)); f != nil && params.ProtoReflect().Has(f) {
			return wire.Response{}, nil, invalid("instance, generation and target are bound by Core")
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
		if s.opt.DebugMenu == nil {
			return wire.Response{}, nil, precondition("debug command menu service is unavailable")
		}
		response = s.opt.DebugMenu(ctx, instance, p)
	case *pb.AdapterCommandsSyncRequest:
		sync, ok := instance.(adapter.CommandSynchronizer)
		if !ok {
			return wire.Response{}, nil, precondition("command synchronizer is unavailable")
		}
		response.Err = sync.SyncCommands(ctx, p.Commands)
		response.Payload = debugPayload(&pb.AdapterCommandsSyncResponse{})
	case *pb.AdapterMediaReadRequest:
		if s.opt.DebugMedia == nil {
			return wire.Response{}, nil, precondition("debug media service is unavailable")
		}
		response = s.opt.DebugMedia(ctx, caller, instance, p)
	}

	if message != nil {
		if s.opt.DebugCall == nil {
			return wire.Response{}, nil, precondition("debug call service is unavailable")
		}
		response = s.opt.DebugCall(ctx, caller, &wire.Inbound{Target: service, Payload: debugPayload(message), TraceID: invocation.TraceID, ParentAttach: invocation})
	}
	return response, output, nil
}

// encodeDebugResult 将已有载荷和平台错误写入同一调试回执，编码失败时返回已有字段。
func encodeDebugResult(trace []byte, response wire.Response, output proto.Message) (debugapi.Result, error) {
	result := debugapi.Result{TraceID: hex.EncodeToString(trace)}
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
		response.Err.TraceId = trace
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
