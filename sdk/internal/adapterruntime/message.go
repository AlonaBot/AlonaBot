package adapterruntime

import (
	"context"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
	"github.com/AlonaBot/AlonaBot/sdk/internal/convert"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
	"github.com/AlonaBot/AlonaBot/sdk/internal/session"
)

// checkMessage runs a read-only preflight and returns the support status with any safe error.
func (r *runtime) checkMessage(ctx context.Context, in *wire.Inbound) wire.Response {
	// 1. Pin the requested instance generation under the state lock.
	request := &pb.AdapterSendRequest{}
	if err := registry.Decode(in.Payload, request); err != nil {
		return session.DispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, err.Error())
	}
	r.mu.Lock()
	e, safe := r.operationEntry(request.InstanceId, request.InstanceGeneration, "")
	if safe != nil {
		r.mu.Unlock()
		return wire.Response{Err: safe}
	}
	instance := e.instance
	r.mu.Unlock()

	// 2. Check the message outside the lock so platform code cannot block other instances.
	status, checkedError := registry.CheckAdapterMessage(r.adapter, instance, ctx, request.Target, request.Chain)
	result := &pb.CheckMessageResponse{Status: convert.SupportStatusToProto(status)}
	return session.ProtoResponse(result, convert.ErrorToProto(checkedError))
}
