package sdk

import (
	"context"
	"encoding/json"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/internal/convert"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
)

// platformAction executes an action with the handler’s parent call and deadline.
func (c *invocation) platformAction(to, name string, version uint32, params any) (json.RawMessage, error) {
	if !c.active.Load() {
		return nil, errcode.FailedPrecondition.New("handler context has expired")
	}
	instance := c.target().GetAdapterInstanceId()
	if instance == "" {
		instance = c.event.GetAdapterInstanceId()
	}
	return callAction(c.ctx, c.inbound, to, name, version, params, instance)
}

// callAction uses the active Session to execute an action, preserving parent identity and partial results.
func callAction(ctx context.Context, parent *wire.Inbound, to string, name string, version uint32, params any, instance string) (json.RawMessage, error) {
	// 1. Resolve and encode the action's target and parameters.
	request, err := convert.ActionRequestToProto(to, name, version, params)
	if err != nil {
		return nil, err
	}
	if to == "" && instance != "" {
		request.AdapterInstanceId = instance
		request.UseDefaultTarget = true
	}
	session, err := currentSession(ctx)
	if err != nil {
		return nil, err
	}
	payload, err := registry.EncodeProtoPayload(request)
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
		if err := decodeInvocation(response.Payload, decoded); err != nil {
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
