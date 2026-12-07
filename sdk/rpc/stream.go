package rpc

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"sync"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	internaldecl "github.com/AlonaBot/AlonaBot/sdk/internal/declaration"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
)

// Stream binds a JSON service to its input, delta and result types. The zero value is invalid.
type Stream[In, Delta, Out any] internaldecl.Stream[In, Delta, Out]

// StreamJSON 声明 JSON 流，调用使用完整目标，提供方可用 /name 登记自有路由。
func StreamJSON[In, Delta, Out any](target string) Stream[In, Delta, Out] {
	return Stream[In, Delta, Out](internaldecl.NewStream[In, Delta, Out](target))
}

// Call 按序调用非 nil 的 onDelta 并等待最终响应。
// 回调失败取消在途流，返回本地与远端错误和已收到的有效终态。
func (s Stream[In, Delta, Out]) Call(ctx context.Context, in In, onDelta func(Delta) error) (Out, error) {
	var zero Out
	target := internaldecl.Stream[In, Delta, Out](s).Target()
	if target == "" {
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
	var mu sync.Mutex
	var sequence uint64
	var closed bool
	deliver := func(delta *pb.ServiceStreamDeltaRequest) error {
		mu.Lock()
		defer mu.Unlock()
		if closed {
			return errcode.NotFound.New("stream call is no longer active")
		}
		if delta.Sequence != sequence {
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
		sequence++
		return nil
	}
	unregister := registry.RegisterStream(session, id, deliver)
	defer unregister()

	// 3. 使用同一 Session 呼叫；结算时在接收锁内关闭流并读取回调错误。
	out, callErr := JSON[In, Out](target).callJSON(child, session, in, id)
	mu.Lock()
	defer mu.Unlock()
	closed = true
	return out, errors.Join(callErr, callbackErr)
}

// randomStreamID 创建 128 位接收标识，由 Session 和在途调用进一步限定。
func randomStreamID() [16]byte {
	var value [16]byte
	rand.Read(value[:])
	return value
}
