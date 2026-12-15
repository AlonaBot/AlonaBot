package registry

import (
	"context"
	"errors"
	"reflect"
	"strings"

	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"google.golang.org/protobuf/proto"
)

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
	session, err := Ready(ctx)
	if err != nil {
		var zero Out
		return zero, err
	}
	return CallProtoOn[In, Out](ctx, session, target, in, requireOutput)
}

// CallProtoOn uses the same activation that supplied the caller's negotiated capabilities.
func CallProtoOn[In, Out any](ctx context.Context, session ReadySession, target string, in In, requireOutput bool) (Out, error) {
	// 1. Encode and send the request in the current call chain.
	var zero Out
	payload, err := EncodeProtoPayload(any(in).(proto.Message))
	if err != nil {
		return zero, errors.Join(errcode.InvalidArgument.New("encode service input"), err)
	}
	response, callErr := Call(ctx, session.Wire(), target, payload)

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
