package rpc

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"sync"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"github.com/AlonaBot/AlonaBot/sdk"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
	permissionapi "github.com/AlonaBot/AlonaBot/sdk/permission"
)

// Stream 绑定 JSON 流的目标、输入、增量及最终结果类型；零值无效。
type Stream[In, Delta, Out any] struct{ target string }

// StreamJSON 声明 JSON 流，调用使用完整目标，提供方可用 /name 登记自有路由。
func StreamJSON[In, Delta, Out any](target string) Stream[In, Delta, Out] {
	return Stream[In, Delta, Out]{target: target}
}

type streamReceiverKey struct {
	session *wire.Session
	id      string
}
type streamReceiver struct {
	mu       sync.Mutex
	sequence uint64
	closed   bool
	deliver  func(*pb.ServiceStreamDeltaRequest) error
}

var streamReceivers sync.Map // 以 Session 与随机流 ID 隔离不同组件的调用。

// init 将流式增量接收入口接入 SDK 内部登记表。
func init() { registry.StreamReceiver = receiveStream }

// Call 按序调用非 nil 的 onDelta 并等待最终响应。
// 回调失败取消在途流，返回本地与远端错误和已收到的有效终态。
func (s Stream[In, Delta, Out]) Call(ctx context.Context, in In, onDelta func(Delta) error) (Out, error) {
	var zero Out
	if s.target == "" {
		return zero, errcode.InvalidArgument.New("invalid stream declaration")
	}
	if onDelta == nil {
		return zero, errcode.InvalidArgument.New("stream callback is nil")
	}
	if _, err := registry.ActiveParent(ctx); err != nil {
		return zero, err
	}

	// 1. 在协商后的 Session 上解析增量契约。
	if err := registry.RequireCapability(ctx, CapabilityStream); err != nil {
		return zero, err
	}
	session, err := registry.Session(ctx)
	if err != nil {
		return zero, err
	}
	schemaID, version, err := registry.JSONType[Delta]()
	if err != nil {
		return zero, err
	}
	_, entry, schemas := registry.Runtime(ctx)
	schemaID = registry.SchemaID(schemas, entry, schemaID)
	schema, err := registry.ResolveSchema(schemas, schemaID)
	if err != nil {
		return zero, err
	}

	// 2. 登记 Session 内的串行接收入口；回调失败即取消初始调用。
	id := fmt.Sprintf("%x", randomStreamID())
	child, cancel := context.WithCancel(ctx)
	defer cancel()
	var callbackErr error
	receiver := &streamReceiver{}
	receiver.deliver = func(delta *pb.ServiceStreamDeltaRequest) error {
		if receiver.closed {
			return errcode.NotFound.New("stream call is no longer active")
		}
		if delta.Sequence != receiver.sequence {
			return errcode.InvalidArgument.New("stream sequence mismatch")
		}
		if delta.Encoding != pb.PayloadEncoding_PAYLOAD_ENCODING_JSON || delta.SchemaId != schemaID || delta.SchemaVersion != version {
			return errcode.InvalidArgument.New("stream delta schema mismatch")
		}
		if err := registry.ValidateJSON(schema, delta.Payload); err != nil {
			return errcode.InvalidArgument.New("invalid stream delta")
		}
		var value Delta
		if err := json.Unmarshal(delta.Payload, &value); err != nil {
			return fmt.Errorf("decode stream delta: %w", err)
		}
		if callbackErr != nil {
			return callbackErr
		}
		callbackErr = onDelta(value)
		if callbackErr != nil {
			cancel()
			return callbackErr
		}
		receiver.sequence++
		return nil
	}
	key := streamReceiverKey{session, id}
	streamReceivers.Store(key, receiver)
	defer streamReceivers.Delete(key)

	// 3. 使用同一 Session 呼叫；结算时在接收锁内关闭流并读取回调错误。
	out, callErr := JSON[In, Out](s.target).callJSON(child, session, in, id)
	receiver.mu.Lock()
	defer receiver.mu.Unlock()
	receiver.closed = true
	return out, errors.Join(callErr, callbackErr)
}

// randomStreamID 创建 128 位接收标识，由 Session 和在途调用进一步限定。
func randomStreamID() [16]byte {
	var value [16]byte
	rand.Read(value[:])
	return value
}

// receiveStream 校验增量封装和 Session 后串行交付，回调成功后才确认该段。
func receiveStream(ctx context.Context, in *wire.Inbound) wire.Response {
	fail := func(err error) wire.Response {
		return wire.Response{Err: &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_INTERNAL, SafeMessage: err.Error()}}
	}

	// 1. 用已认证 Session 和接收 ID 找到在途流。
	if err := registry.RequireCapability(ctx, CapabilityStream); err != nil {
		return fail(err)
	}
	session, err := registry.Session(ctx)
	if err != nil {
		return fail(err)
	}
	request := &pb.ServiceStreamDeltaRequest{}
	if err := registry.Decode(in.Payload, request); err != nil {
		return fail(err)
	}
	value, ok := streamReceivers.Load(streamReceiverKey{session, request.StreamId})
	if !ok {
		return wire.Response{Err: &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_NOT_FOUND, SafeMessage: "stream call is no longer active"}}
	}

	// 2. 在流的锁内执行回调，成功后组装 ACK。
	receiver := value.(*streamReceiver)
	receiver.mu.Lock()
	defer receiver.mu.Unlock()
	if err := receiver.deliver(request); err != nil {
		return fail(err)
	}
	payload, err := registry.EncodeProtoPayload(&pb.ServiceStreamDeltaResponse{})
	if err != nil {
		return fail(err)
	}
	return wire.Response{Payload: payload}
}

// StreamHandler 处理 JSON 流；emit 在接收方确认增量后返回。
type StreamHandler[In, Delta, Out any] = func(*sdk.RPCContext, In, func(Delta) error) (Out, error)

// RegisterStream 开始登记流式方法，与普通方法共用服务名空间和收集顺序。
func RegisterStream[In, Delta, Out any](owner sdk.Registrar, declaration Stream[In, Delta, Out]) *StreamBuilder[In, Delta, Out] {
	return &StreamBuilder[In, Delta, Out]{builder: Register(owner, JSON[In, Out](declaration.target))}
}

// StreamBuilder 配置流式方法的登记规则，Handle 结束配置。
type StreamBuilder[In, Delta, Out any] struct{ builder *Builder[In, Out] }

// Access 覆盖访问级别和允许名单副本，收集时校验组合。
func (b *StreamBuilder[In, Delta, Out]) Access(a Access, ids ...string) *StreamBuilder[In, Delta, Out] {
	b.builder.Access(a, ids...)
	return b
}

// Permission 覆盖要求的权限；零值清除要求。
func (b *StreamBuilder[In, Delta, Out]) Permission(required permissionapi.Permission) *StreamBuilder[In, Delta, Out] {
	b.builder.Permission(required)
	return b
}

// Priority 覆盖发现与执行顺序的优先级，数值越小越先。
func (b *StreamBuilder[In, Delta, Out]) Priority(priority int32) *StreamBuilder[In, Delta, Out] {
	b.builder.Priority(priority)
	return b
}

// Reentrant 设置受控回调重入许可。
func (b *StreamBuilder[In, Delta, Out]) Reentrant() *StreamBuilder[In, Delta, Out] {
	b.builder.Reentrant()
	return b
}

// Optional 设置流式方法的可选标记，由调用方决定如何处理调用错误。
func (b *StreamBuilder[In, Delta, Out]) Optional() *StreamBuilder[In, Delta, Out] {
	b.builder.Optional()
	return b
}

// Handle 保存 Handler 并递增登记次数；收集时编译 Delta Schema，每次调用独立维护序号。
func (b *StreamBuilder[In, Delta, Out]) Handle(handler StreamHandler[In, Delta, Out]) {
	registration := b.builder.builder
	registration.Scope.Check()
	registration.Handles++
	registration.Prepare = func() (registry.Service[*sdk.RPCContext], error) {
		if handler == nil {
			return registry.Service[*sdk.RPCContext]{}, errors.New("stream handler is nil")
		}

		// 1. 为当前登记快照解析增量身份和校验器。
		id, version, err := registry.JSONType[Delta]()
		if err != nil {
			return registry.Service[*sdk.RPCContext]{}, err
		}
		schemas := registration.Scope.Services.Schemas
		id = registry.SchemaID(schemas, registration.Scope.Entry(), id)
		schema, err := registry.ResolveSchema(schemas, id)
		if err != nil {
			return registry.Service[*sdk.RPCContext]{}, err
		}
		registration.DeltaSchemaID, registration.DeltaSchemaVersion = id, version

		// 2. 复用终态编解码，为每次调用绑定经过 Core 认证的提供方流 ID。
		return b.builder.prepareJSON(func(c *sdk.RPCContext, in In) (Out, error) {
			var zero Out
			if err := registry.RequireCapability(c, CapabilityStream); err != nil {
				return zero, err
			}
			streamID := registry.StreamID(c)
			if streamID == "" {
				return zero, errcode.InvalidArgument.New("stream invocation is missing stream_id")
			}

			var sequence uint64
			var emitMu sync.Mutex // 同一次调用的 emit 串行化，ACK 后才推进序号。
			emit := func(delta Delta) error {
				emitMu.Lock()
				defer emitMu.Unlock()

				// 1. 校验增量契约后才向接收方发送。
				data, err := json.Marshal(delta)
				if err != nil {
					return fmt.Errorf("encode stream delta: %w", err)
				}
				if err := registry.ValidateJSON(schema, data); err != nil {
					return fmt.Errorf("validate stream delta: %w", err)
				}

				// 2. 收到 ACK 后推进本次调用的序号。
				_, err = registry.Proto[*pb.ServiceStreamDeltaRequest, *pb.ServiceStreamDeltaResponse](wire.ServiceStreamEmit).Call(c, &pb.ServiceStreamDeltaRequest{StreamId: streamID, Sequence: sequence, Encoding: pb.PayloadEncoding_PAYLOAD_ENCODING_JSON, SchemaId: id, SchemaVersion: version, Payload: data})
				if err == nil {
					sequence++
				}
				return err
			}
			return handler(c, in, emit)
		})
	}
}

var _ sdk.Builder[StreamHandler[int, int, int]] = (*StreamBuilder[int, int, int])(nil)
