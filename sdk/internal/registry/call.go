package registry

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"reflect"
	"strings"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/wire"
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

	return wire.Payload{Encoding: pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF, SchemaID: validate.SchemaID(message), SchemaVersion: SchemaVersion, Bytes: encoded}, nil
}

// Session returns the active component Session. The root SDK installs it during package initialization.
var Session = func(context.Context) (*wire.Session, error) {
	return nil, errcode.FailedPrecondition.New("plugin session is not active")
}

// Call sends a fixed-service request with the parent invocation when available and converts errors to their public codes.
var Call func(context.Context, *wire.Session, string, wire.Payload) (wire.Payload, error)

// Decode checks the protobuf encoding and schema identity before writing the response to its destination.
var Decode func(wire.Payload, proto.Message) error

// Logger returns a logger bound to ctx and its component, if the SDK is running one.
var Logger = func(ctx context.Context) *slog.Logger { return BindLogger(ctx, slog.Default()) }

// Runtime returns the active component identity and its service schema resources.
// inferSchemas is true when an ordinary build can derive a missing service schema.
var Runtime func(context.Context) (pluginID, entry string, schemas map[string][]byte, inferSchemas bool)

// Parent returns the handler invocation and whether it is active. A background context has no parent.
var Parent func(context.Context) (*wire.Inbound, bool)

// ActiveParent returns the live parent, nil for a background call or [errcode.FailedPrecondition] for an expired handler context.
func ActiveParent(ctx context.Context) (*wire.Inbound, error) {
	parent, active := Parent(ctx)
	if parent != nil && !active {
		return nil, errcode.FailedPrecondition.New("handler context has expired")
	}
	return parent, nil
}

// Action dispatches independent platform actions from background clients.
var Action func(context.Context, string, string, uint32, any) (json.RawMessage, error)

// ProtoSpec binds an internal Core service target to its request and response types.
type ProtoSpec[In, Out any] struct{ target string }

// Proto declares an internal fixed protobuf service.
func Proto[In, Out any](target string) ProtoSpec[In, Out] { return ProtoSpec[In, Out]{target: target} }

// CheckProtoTypes checks the Go type shape of In and Out. Each must be a
// concrete named package type or a pointer to one, with no generic type
// arguments. The caller must separately ensure both implement [proto.Message].
func CheckProtoTypes[In, Out any]() error {
	for _, typ := range [...]reflect.Type{reflect.TypeFor[In](), reflect.TypeFor[Out]()} {
		named := typ
		if typ.Kind() == reflect.Pointer {
			named = typ.Elem()
		}
		if named.Kind() == reflect.Interface || named.PkgPath() == "" || strings.Contains(named.Name(), "[") {
			return errcode.InvalidArgument.Errorf("protobuf type must be a concrete named message type: %s", typ)
		}
	}
	return nil
}

// NewMessage allocates an instance of the supplied protobuf message type.
// T must implement [proto.Message], and its zero value must support
// ProtoReflect. A generated protobuf message pointer meets this requirement.
func NewMessage[T any]() proto.Message {
	var message T
	return any(message).(proto.Message).ProtoReflect().Type().New().Interface()
}

// Call invokes the fixed endpoint and requires the declared protobuf payload on success.
func (s ProtoSpec[In, Out]) Call(ctx context.Context, in In) (Out, error) {
	return CallProto[In, Out](ctx, s.target, in, true)
}

// CallProto invokes a protobuf service in the current call chain, preserving a decoded result alongside an error. Set requireOutput to reject a successful response without a payload.
func CallProto[In, Out any](ctx context.Context, target string, in In, requireOutput bool) (Out, error) {
	// 1. Get the active Session and encode the request before sending it in the current call chain.
	var zero Out
	session, err := Session(ctx)
	if err != nil {
		return zero, err
	}
	payload, err := EncodeProtoPayload(any(in).(proto.Message))
	if err != nil {
		return zero, errors.Join(errcode.InvalidArgument.New("encode service input"), err)
	}
	response, callErr := Call(ctx, session, target, payload)

	// 2. Decode any response payload even when Core returns an error with it.
	if response.SchemaID == "" && (callErr != nil || !requireOutput) {
		return zero, callErr
	}
	out := NewMessage[Out]()
	if err := Decode(response, out); err != nil {
		return zero, errors.Join(callErr, errcode.Internal.New("decode service output"), err)
	}
	return out.(Out), callErr
}
