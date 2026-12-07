package sdk

import (
	"context"

	"github.com/AlonaBot/AlonaBot/contracts/adapterops"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"github.com/AlonaBot/AlonaBot/sdk/adapter"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
)

// operations 从冻结的具体操作资格返回目录，查询结束前复核原实例代次；fixture 沿用显式账号能力。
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

	// 2. 目录与直接调用共用冻结的具体操作资格，平台动作沿用注册声明。
	response := &pb.AdapterOperationsResponse{}
	for _, op := range adapterops.All() {
		if r.supportsOperation(instance, capabilities, op.RPC) {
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

// supportsOperation 查询生产 Session 的冻结操作资格；fixture 按显式账号能力与动态接口筛选。
func (r *adapterRuntime) supportsOperation(instance adapter.Instance, capabilities []*pb.Capability, rpc string) bool {
	// 1. 生产路径仅使用冻结资格，通用实例查询沿用空 RPC。
	if rpc == "" {
		return true
	}
	if r.fixture == nil {
		return registry.AdapterSupportsOperation(r.adapter, rpc)
	}

	// 2. fixture 的动态接口与显式账号能力取交集，能力名称复用标准目录。
	supported := false
	switch rpc {
	case adapterops.SendRPC, adapterops.CheckMessageRPC:
		supported = true
	case adapterops.EditRPC:
		_, supported = instance.(adapter.Editor)
	case adapterops.DeleteRPC:
		_, supported = instance.(adapter.Deleter)
	case adapterops.MediaReadRPC:
		_, supported = instance.(adapter.PlatformFileReader)
	case adapterops.NodesRPC:
		_, supported = instance.(adapter.NodesReader)
	case adapterops.SyncRPC:
		_, supported = instance.(adapter.CommandSynchronizer)
	case adapterops.MenuRPC:
		_, supported = instance.(adapter.CommandMenuController)
	}
	for _, operation := range adapterops.All() {
		if operation.RPC == rpc {
			required := operation.Capability
			if rpc == adapterops.SendRPC {
				required = adapterops.SendCapability
			}
			return supported && adapterHasCapability(capabilities, required)
		}
	}
	return false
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
