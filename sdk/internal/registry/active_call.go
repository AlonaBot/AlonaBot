package registry

import (
	"context"
	"fmt"
	"sync/atomic"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"google.golang.org/protobuf/proto"
)

// SchemaVersion is the wire schema version of SDK fixed service calls.
const SchemaVersion = 1

// EncodeProtoPayload wraps a protobuf message at the SDK's wire schema version. It returns the marshal error for the caller to classify.
func EncodeProtoPayload(message proto.Message) (wire.Payload, error) {
	encoded, err := proto.Marshal(message)
	if err != nil {
		return wire.Payload{}, err
	}

	version := uint32(SchemaVersion)
	if patch, ok := message.(*pb.ConfigPatchRequest); ok {
		version = wire.ConfigPatchSchemaVersion(patch.PresetId)
	}
	return wire.Payload{Encoding: pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF, SchemaID: validate.SchemaID(message), SchemaVersion: version, Bytes: encoded}, nil
}

type invocationKey struct{}

type invocation struct {
	inbound *wire.Inbound
	active  *atomic.Bool
}

// WithParent links a child call to the handler's live expiration flag.
func WithParent(ctx context.Context, in *wire.Inbound, active *atomic.Bool) context.Context {
	return context.WithValue(ctx, invocationKey{}, invocation{in, active})
}

// Parent returns the inbound call and its current lifetime state.
func Parent(ctx context.Context) (*wire.Inbound, bool) {
	c, ok := ctx.Value(invocationKey{}).(invocation)
	if !ok {
		return nil, false
	}
	return c.inbound, c.active.Load()
}

// ActiveParent returns the live parent, nil for a background call or [errcode.FailedPrecondition] for an expired handler context.
func ActiveParent(ctx context.Context) (*wire.Inbound, error) {
	parent, active := Parent(ctx)
	if parent != nil && !active {
		return nil, errcode.FailedPrecondition.New("handler context has expired")
	}
	return parent, nil
}

// Call invokes an RPC under the active parent call and retains any partial result on error.
func Call(ctx context.Context, session *wire.Session, target string, payload wire.Payload) (wire.Payload, error) {
	// 1. Check the handler lifetime before forwarding its call identity.
	parent, err := ActiveParent(ctx)
	if err != nil {
		return wire.Payload{}, err
	}

	request := wire.Request{Target: target, Payload: payload}
	if parent != nil {
		request.ParentCallID = parent.CallID
		request.TraceID = parent.TraceID
	}

	// 2. Preserve partial output when mapping a wire error to its public code.
	response, err := session.Call(ctx, request)
	if err != nil {
		info := err.(*wire.CallError).ErrorInfo
		return response.Payload, &errcode.Error{Code: errcode.Code(validate.PublicCode(info.GetCode())), Message: info.GetSafeMessage()}
	}
	return response.Payload, nil
}

// Decode checks the encoding, schema ID and version before decoding into message.
func Decode(payload wire.Payload, message proto.Message) error {
	if payload.Encoding != pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF || payload.SchemaID != validate.SchemaID(message) || payload.SchemaVersion != SchemaVersion {
		return fmt.Errorf("expected %s protobuf schema version %d", message.ProtoReflect().Descriptor().Name(), SchemaVersion)
	}

	if err := proto.Unmarshal(payload.Bytes, message); err != nil {
		return fmt.Errorf("decode %s: %w", message.ProtoReflect().Descriptor().Name(), err)
	}
	return nil
}
