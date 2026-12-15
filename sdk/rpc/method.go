// Package rpc declares, discovers and calls typed services.
//
// Create a JSON or Protobuf [Method] using [JSON] or [Proto]. Use [StreamJSON]
// for acknowledged JSON deltas and [Discover] for the services visible to the
// caller. Register a provider with sdk.Plugin.RPC or sdk.Plugin.RPCStream.
//
// See [Typed RPC].
//
// [Typed RPC]: https://alonabot.github.io/en/docs/advanced/services#typed-rpc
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

// Access controls which callers may invoke a service directly.
type Access int

const (
	// AccessPrivate allows Core and the owning plugin. This is the default.
	AccessPrivate Access = Access(registry.AccessPrivate)
	// AccessAllowlist also allows explicitly listed plugins.
	AccessAllowlist Access = Access(registry.AccessAllowlist)
	// AccessPublic allows activated plugins.
	AccessPublic Access = Access(registry.AccessPublic)
)

// Method binds an RPC target to its input and output types. The zero value is invalid.
type Method[In, Out any] internaldecl.Method[In, Out]

// JSON declares a typed JSON method.
//
// Name the provider when declaring a method in a calling plugin.
//
//	lookup := rpc.JSON[LookupInput, LookupOutput]("alonabot-plugin-weather/lookup")
//
// Use a local target when registering a provider method.
//
//	lookup := rpc.JSON[LookupInput, LookupOutput]("/lookup")
//	p.RPC(lookup).Access(rpc.AccessPublic).
//		Handle(func(c *sdk.RPCContext, req LookupInput) (LookupOutput, error) {
//			return LookupOutput{}, nil
//		})
//
// Use a full plugin_id/name target to call. A provider may declare /name to
// bind the route to its own plugin. In and Out must be named package-level
// types whose JSON schemas are available to the calling session.
func JSON[In, Out any](target string) Method[In, Out] {
	return Method[In, Out](internaldecl.NewMethod[In, Out](target, pb.PayloadEncoding_PAYLOAD_ENCODING_JSON))
}

// Proto declares a Protobuf method using schema version 1.
//
//	status := rpc.Proto[*emptypb.Empty, *wrapperspb.StringValue]("alonabot-plugin-weather/status")
//
// Use concrete Protobuf message pointer types. A provider can register /name,
// while a caller uses the complete destination. Core's fixed service targets
// also work when the corresponding request and response types are used.
func Proto[In, Out proto.Message](target string) Method[In, Out] {
	return Method[In, Out](internaldecl.NewMethod[In, Out](target, pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF))
}

// Call sends in to the declared target and returns its result.
//
//	result, err := lookup.Call(ctx, LookupInput{City: "Tokyo"})
//
// Pass a handler context to link the call to its active parent. Use an
// independent context for background calls in a standalone component.
// An invalid declaration or JSON input returns [errcode.InvalidArgument].
// A valid response payload is returned even when it accompanies a remote error.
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
	session, err := registry.Ready(ctx)
	if err != nil {
		return zero, err
	}
	return s.callJSON(ctx, session, in, "")
}

// callJSON checks and exchanges JSON payloads on the given session. A nonempty streamID routes the call through the streaming endpoint.
func (s Method[In, Out]) callJSON(ctx context.Context, session registry.ReadySession, in In, streamID string) (Out, error) {
	// 1. Resolve input and output schema identities and validators for this session.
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
	_, entry, schemas, inferSchemas := session.Runtime()
	inputID = registry.SchemaID(schemas, entry, inputID)
	outputID = registry.SchemaID(schemas, entry, outputID)
	inputSchema, err := registry.ResolveCallSchema[In](schemas, inputID, inferSchemas)
	if err != nil {
		return out, err
	}
	outputSchema, err := registry.ResolveCallSchema[Out](schemas, outputID, inferSchemas)
	if err != nil {
		return out, err
	}

	// 2. Prepare a validated input payload, with a receiver ID for streaming calls.
	encoded, err := json.Marshal(in)
	if err != nil {
		return out, errors.Join(errcode.InvalidArgument.New("encode service input"), err)
	}
	if err := registry.ValidateJSON(inputSchema, encoded); err != nil {
		// Keep raw input values out of public errors and logs.
		registry.Logger(ctx).Debug(fmt.Sprintf("Input for service %s does not match schema %s", declaredTarget, inputID), "target", declaredTarget, "schema_id", inputID)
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

	// 3. Decode any valid final payload alongside the remote error.
	response, callErr := registry.Call(ctx, session.Wire(), target, payload)
	if response.SchemaID == "" {
		return out, callErr
	}
	if response.Encoding != pb.PayloadEncoding_PAYLOAD_ENCODING_JSON || response.SchemaID != outputID || response.SchemaVersion != outputVersion {
		return out, errors.Join(callErr, errcode.Internal.New("expected JSON service output"))
	}
	if err := registry.ValidateJSON(outputSchema, response.Bytes); err != nil {
		registry.Logger(ctx).Debug(fmt.Sprintf("Output from service %s does not match schema %s", declaredTarget, outputID), "target", declaredTarget, "schema_id", outputID)
		return out, errors.Join(callErr, errcode.Internal.Errorf("invalid service output for %q", declaredTarget))
	}
	if err := json.Unmarshal(response.Bytes, &out); err != nil {
		var zero Out
		return zero, errors.Join(callErr, errcode.Internal.New("decode service output"), err)
	}
	return out, callErr
}
