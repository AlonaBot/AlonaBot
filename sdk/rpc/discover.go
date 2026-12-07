package rpc

import (
	"context"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
)

const (
	// CapabilityDiscover 标识身份过滤的服务发现协议。
	CapabilityDiscover = validate.CapabilityServiceDiscover
	// CapabilityStream 标识有背压的服务增量传输。
	CapabilityStream = validate.CapabilityServiceStream
)

// Filter 按 Schema ID 及版本筛选；空 ID 或零版本分别表示不限该字段。
type Filter struct {
	InputSchemaID       string
	InputSchemaVersion  uint32
	OutputSchemaID      string
	OutputSchemaVersion uint32
}

// Descriptor describes a discoverable service's target, identity, priority,
// schemas, and registration options.
type Descriptor struct {
	Target              string
	PluginID            string
	RouteID             string
	Priority            int32
	InputSchemaID       string
	InputSchemaVersion  uint32
	OutputSchemaID      string
	OutputSchemaVersion uint32
	DeltaSchemaID       string
	DeltaSchemaVersion  uint32
	Reentrant           bool
	Optional            bool // Marks a service that callers may skip on a call-level error.
}

// Discover lists services accessible to the current caller, including suspended
// services that can be woken on demand, without waking them.
//
//	descriptors, err := rpc.Discover(ctx, rpc.Filter{InputSchemaID: inputID})
//
// A zero filter matches all accessible services. Core sorts the results by
// priority, plugin ID, and route ID. Capability or call errors are returned.
func Discover(ctx context.Context, filter Filter) ([]Descriptor, error) {
	// 1. Query the service catalog after confirming support for discovery.
	if err := registry.RequireCapability(ctx, CapabilityDiscover); err != nil {
		return nil, err
	}

	response, err := registry.Proto[*pb.ServiceDiscoverRequest, *pb.ServiceDiscoverResponse](wire.ServiceDiscover).Call(ctx, &pb.ServiceDiscoverRequest{InputSchemaId: filter.InputSchemaID, InputSchemaVersion: filter.InputSchemaVersion, OutputSchemaId: filter.OutputSchemaID, OutputSchemaVersion: filter.OutputSchemaVersion})
	if err != nil {
		return nil, err
	}

	// 2. Preserve Core's ordering and project the registration fields callers can use.
	result := make([]Descriptor, 0, len(response.GetServices()))
	for _, item := range response.GetServices() {
		route := item.GetRoute()
		service := route.GetService()
		result = append(result, Descriptor{
			Target: item.GetTarget(), PluginID: item.GetPluginId(), RouteID: route.GetRouteId(),
			Priority:      route.GetPriority(),
			InputSchemaID: route.GetInputSchemaId(), InputSchemaVersion: route.GetInputSchemaVersion(),
			OutputSchemaID: route.GetOutputSchemaId(), OutputSchemaVersion: route.GetOutputSchemaVersion(),
			DeltaSchemaID: service.GetDeltaSchemaId(), DeltaSchemaVersion: service.GetDeltaSchemaVersion(),
			Reentrant: service.GetReentrant(), Optional: service.GetOptional(),
		})
	}

	return result, nil
}
