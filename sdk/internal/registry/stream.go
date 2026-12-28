package registry

import (
	"context"
	"sync"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
)

type streamKey struct{}

// WithStreamID binds the in-flight stream ID authenticated by Core to ctx.
func WithStreamID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, streamKey{}, id)
}

// StreamID returns the stream ID bound to the provider context, or an empty string if absent.
func StreamID(ctx context.Context) string { id, _ := ctx.Value(streamKey{}).(string); return id }

type streamReceiverKey struct {
	session *wire.Session
	id      string
}

var streamReceivers = struct {
	sync.RWMutex
	callbacks map[streamReceiverKey]func(*pb.ServiceStreamDeltaRequest) error
}{callbacks: make(map[streamReceiverKey]func(*pb.ServiceStreamDeltaRequest) error)}

// RegisterStream binds delivery to the original caller's session and returns its unregister function.
func RegisterStream(session *wire.Session, id string, deliver func(*pb.ServiceStreamDeltaRequest) error) func() {
	key := streamReceiverKey{session, id}
	streamReceivers.Lock()
	streamReceivers.callbacks[key] = deliver
	streamReceivers.Unlock()
	return func() {
		streamReceivers.Lock()
		delete(streamReceivers.callbacks, key)
		streamReceivers.Unlock()
	}
}

// ReceiveStream validates and delivers a forwarded delta, acknowledging it after the callback succeeds.
func ReceiveStream(ctx context.Context, in *wire.Inbound) wire.Response {
	fail := func(err error) wire.Response {
		return wire.Response{Err: &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_INTERNAL, SafeMessage: err.Error()}}
	}

	// 1. Locate the active stream using the authenticated session and stream ID.
	session, err := Ready(ctx)
	if err != nil {
		return fail(err)
	}
	if err := session.RequireCapability(validate.CapabilityServiceStream); err != nil {
		return fail(err)
	}
	request := &pb.ServiceStreamDeltaRequest{}
	if err := Decode(in.Payload, request); err != nil {
		return fail(err)
	}
	streamReceivers.RLock()
	deliver := streamReceivers.callbacks[streamReceiverKey{session.Wire(), request.StreamId}]
	streamReceivers.RUnlock()
	if deliver == nil {
		return wire.Response{Err: &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_NOT_FOUND, SafeMessage: "stream call is no longer active"}}
	}

	// 2. Leave serialization to the individual stream and acknowledge delivery.
	if err := deliver(request); err != nil {
		return fail(err)
	}
	payload, err := EncodeProtoPayload(&pb.ServiceStreamDeltaResponse{})
	if err != nil {
		return fail(err)
	}
	return wire.Response{Payload: payload}
}
