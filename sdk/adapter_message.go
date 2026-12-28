package sdk

import (
	"context"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
	"github.com/AlonaBot/AlonaBot/sdk/internal/convert"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
)

// checkMessage runs a read-only preflight and returns the support status with any safe error.
func (r *adapterRuntime) checkMessage(ctx context.Context, in *wire.Inbound) wire.Response {
	// 1. Pin the requested instance generation under the state lock.
	request := &pb.AdapterSendRequest{}
	if err := registry.Decode(in.Payload, request); err != nil {
		return dispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, err.Error())
	}
	r.mu.Lock()
	entry, safe := r.operationEntry(request.InstanceId, request.InstanceGeneration, "")
	if safe != nil {
		r.mu.Unlock()
		return wire.Response{Err: safe}
	}
	instance := entry.instance
	r.mu.Unlock()

	// 2. Check the message outside the lock so platform code cannot block other instances.
	status, checkedError := registry.CheckAdapterMessage(r.adapter, instance, ctx, request.Target, request.Chain)
	result := &pb.CheckMessageResponse{Status: convert.SupportStatusToProto(status)}
	return adapterResponse(result, convert.ErrorToProto(checkedError))
}
