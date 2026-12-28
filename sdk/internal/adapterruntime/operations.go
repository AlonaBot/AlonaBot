package adapterruntime

import (
	"context"

	"github.com/AlonaBot/AlonaBot/contracts/adapterops"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
	adapter "github.com/AlonaBot/AlonaBot/sdk/internal/adapterhost"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
	"github.com/AlonaBot/AlonaBot/sdk/internal/session"
)

// operations returns the operation catalog for a live instance and rejects a generation that changed during discovery.
func (r *runtime) operations(_ context.Context, in *wire.Inbound) wire.Response {
	// 1. Capture the live instance and its capabilities under the state lock.
	request := &pb.AdapterOperationsRequest{}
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
	core := e.core
	capabilities := e.capabilities
	r.mu.Unlock()

	// 2. Apply the same eligibility checks as direct calls and append declared platform actions.
	response := &pb.AdapterOperationsResponse{}
	for _, op := range adapterops.All() {
		if r.supportsOperation(instance, capabilities, op.RPC) {
			response.Operations = append(response.Operations, op.Declaration())
		}
	}
	response.Operations = append(response.Operations, r.protocolDescriptor.Actions...)

	// 3. Recheck the instance before returning so a restart cannot publish an obsolete catalog.
	r.mu.Lock()
	current := r.instances[request.InstanceId]
	available := current == e && !e.busy && e.core == core && !e.core.stopped.Load()
	r.mu.Unlock()
	if !available {
		return session.DispatchError(pb.ErrorCode_ERROR_CODE_UNAVAILABLE, "adapter instance changed during discovery")
	}
	return session.ProtoResponse(response, nil)
}

// supportsOperation uses frozen declarations in production and explicit capabilities and interfaces in fixtures.
func (r *runtime) supportsOperation(instance adapter.Instance, capabilities []*pb.Capability, rpc string) bool {
	if rpc == "" {
		return true
	}
	if r.fixture == nil {
		return registry.AdapterSupportsOperation(r.adapter, rpc)
	}

	// A fixture may supply capability flags. They cannot add an interface the instance lacks.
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
			return supported && hasCapability(capabilities, required)
		}
	}
	return false
}

// hasCapability checks for a supported capability at the catalog version. An empty name requires none.
func hasCapability(capabilities []*pb.Capability, name string) bool {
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
