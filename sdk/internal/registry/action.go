package registry

import (
	"context"
	"encoding/json"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/internal/convert"
)

// CallAction uses the active Session to execute an action, preserving parent identity and partial results.
func CallAction(ctx context.Context, parent *wire.Inbound, to string, name string, version uint32, params any, instance string) (json.RawMessage, error) {
	return callAction(ctx, parent, to, name, version, params, instance, false, 0, "", "")
}

// CallSelectedAction passes a bound target and its discovered identity.
// Core may omit the conversation from an account-scoped platform request,
// but must still check the selected conversation's profile. An undiscovered
// client supplies zero for epoch; that is not an authorization bypass.
func CallSelectedAction(ctx context.Context, parent *wire.Inbound, to, name string, version uint32, params any, epoch uint64, account, model string) (json.RawMessage, error) {
	return callAction(ctx, parent, to, name, version, params, "", true, epoch, account, model)
}

// callAction keeps handler and background invocations on the same wire path.
func callAction(ctx context.Context, parent *wire.Inbound, to, name string, version uint32, params any, instance string, resolve bool, epoch uint64, account, model string) (json.RawMessage, error) {
	// 1. Resolve and encode the action's target and parameters.
	request, err := convert.ActionRequestToProto(to, name, version, params)
	if err != nil {
		return nil, err
	}
	// Scope resolution is meaningful only for a selected conversation.
	// A plain instance ID must not synthesize a chat for a chat-only action.
	request.ResolveScope = resolve && request.To != nil
	request.RegistryEpoch = epoch
	request.ExpectedAccount = account
	request.ApprovedByModel = model
	if to == "" && instance != "" {
		request.AdapterInstanceId = instance
		request.UseDefaultTarget = true
	}
	session, err := WireSession(ctx)
	if err != nil {
		return nil, err
	}
	payload, err := EncodeProtoPayload(request)
	if err != nil {
		return nil, errcode.InvalidArgument.New("encode ActionRequest: " + err.Error())
	}

	// 2. Preserve the parent call for handlers. Background tasks supply their own cancellation and deadline.
	call := wire.Request{Target: wire.ServiceAction, Payload: payload}
	if parent != nil {
		call.ParentCallID = parent.CallID
		call.TraceID = parent.TraceID
	}
	response, callError := session.Call(ctx, call)

	// 3. Decode any result before returning the safe error that may accompany it.
	var result json.RawMessage
	if response.Payload.SchemaID != "" {
		decoded := &pb.ActionResponse{}
		if err := Decode(response.Payload, decoded); err != nil {
			return nil, errcode.Internal.New(err.Error())
		}
		if decoded.ResultJson != "" {
			result = json.RawMessage(decoded.ResultJson)
		}
	}
	if response.Err != nil {
		return result, convert.ErrorFromProto(response.Err)
	}
	if callError != nil {
		return result, errcode.Code(wire.CodeOf(callError)).New(callError.Error())
	}
	if len(result) == 0 {
		return nil, errcode.Internal.New("missing action result")
	}
	return result, nil
}

// ActionCaller restricts raw dispatch to SDK implementations.
type ActionCaller interface{ actionCall() ActionCall }

// ActionCall binds dispatch to the original caller's identity and target.
type ActionCall func(to, name string, version uint32, params any) (json.RawMessage, error)

// actionCall exposes the bound operation only inside the registry.
func (f ActionCall) actionCall() ActionCall { return f }

// DispatchAction runs the bound operation and preserves partial results.
func DispatchAction(c ActionCaller, to, name string, version uint32, params any) (json.RawMessage, error) {
	return c.actionCall()(to, name, version, params)
}
