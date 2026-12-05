package sdk

import (
	"context"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"github.com/AlonaBot/AlonaBot/sdk/internal/convert"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
)

// checkMessage 按实例代次取得冻结分发，在锁外执行只读预检并保留状态和安全错误。
func (r *adapterRuntime) checkMessage(ctx context.Context, in *wire.Inbound) wire.Response {
	// 1. 解码请求，在运行锁下核对实例代次并取得本次执行对象。
	request := &pb.AdapterSendRequest{}
	if err := decodeInvocation(in.Payload, request); err != nil {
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

	// 2. 在锁外执行只读预检，允许结果与安全错误同时返回。
	status, checkedError := registry.CheckAdapterMessage(r.adapter, instance, ctx, request.Target, request.Chain, request.MarkdownReply)
	result := &pb.CheckMessageResponse{Status: convert.SupportStatusToProto(status)}
	return adapterResponse(result, convert.ErrorToProto(checkedError))
}
