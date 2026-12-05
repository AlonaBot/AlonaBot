package sdk

import (
	"context"

	"github.com/AlonaBot/AlonaBot/contracts/adapterops"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"github.com/AlonaBot/AlonaBot/sdk/adapter"
)

// operations 从冻结声明及当前账号方法集返回可执行操作，查询结束前复核原实例代次。
func (r *adapterRuntime) operations(_ context.Context, in *wire.Inbound) wire.Response {
	// 1. 按实例代次取得运行对象与本次 Session 的冻结能力。
	request := &pb.AdapterOperationsRequest{}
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
	core := entry.core
	capabilities := entry.capabilities
	r.mu.Unlock()

	// 2. 标准目录同时要求冻结声明和实际接口，平台动作沿用注册声明。
	response := &pb.AdapterOperationsResponse{}
	for _, op := range adapterops.All() {
		supported := false
		switch op.RPC {
		case wire.ServiceAdapterSend:
			supported = true
		case wire.ServiceAdapterEdit:
			_, supported = instance.(adapter.Editor)
		case wire.ServiceAdapterDelete:
			_, supported = instance.(adapter.Deleter)
		case wire.ServiceAdapterMediaRead:
			_, supported = instance.(adapter.MediaSource)
		case wire.ServiceAdapterCheckMessage:
			supported = true
		case wire.ServiceAdapterReadNodes:
			_, supported = instance.(adapter.NodesReader)
		case wire.ServiceAdapterCommandsSync:
			_, supported = instance.(adapter.CommandSynchronizer)
		case wire.ServiceAdapterCommandMenu:
			_, supported = instance.(adapter.CommandMenuController)
		}
		required := op.Capability
		if r.fixture != nil && op.RPC == wire.ServiceAdapterSend {
			required = adapterops.SendCapability
		}
		supported = supported && adapterHasCapability(capabilities, required)
		if supported {
			response.Operations = append(response.Operations, op.Declaration())
		}
	}
	response.Operations = append(response.Operations, r.protocolDescriptor.Actions...)

	// 3. 发布目录前复核原实例，阻止重启期间返回旧代次目录。
	r.mu.Lock()
	current := r.instances[request.InstanceId]
	available := current == entry && !entry.busy && entry.core == core && !entry.core.stopped.Load()
	r.mu.Unlock()
	if !available {
		return dispatchError(pb.ErrorCode_ERROR_CODE_UNAVAILABLE, "adapter instance changed during discovery")
	}
	return adapterResponse(response, nil)
}

// adapterHasCapability 按标准版本查询已冻结的能力；空名称表示操作无需额外能力。
func adapterHasCapability(capabilities []*pb.Capability, name string) bool {
	if name == "" {
		return true
	}
	for _, capability := range capabilities {
		if capability.Name == name && capability.Version == adapterops.Version && capability.Supported {
			return true
		}
	}
	return false
}
