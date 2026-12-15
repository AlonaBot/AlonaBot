package rpc

import (
	"context"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
)

const (
	// CapabilityDiscover identifies service discovery filtered by caller identity.
	CapabilityDiscover = validate.CapabilityServiceDiscover
	// CapabilityStream identifies acknowledged streaming with backpressure.
	CapabilityStream = validate.CapabilityServiceStream
)

// Filter matches schema IDs and versions. An empty ID or zero version leaves that field unrestricted.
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

// Discover lists services visible to the calling plugin without waking
// suspended providers.
//
// List visible services without filtering their schemas.
//
//	services, err := rpc.Discover(ctx, rpc.Filter{})
//	if err != nil {
//		return err
//	}
//	for _, service := range services {
//		c.Logger().Debug("visible service", "target", service.Target)
//	}
//
// Require a compatible input and output before choosing a provider.
//
//	services, err := rpc.Discover(ctx, rpc.Filter{
//		InputSchemaID: inputID, InputSchemaVersion: 1,
//		OutputSchemaID: outputID, OutputSchemaVersion: 1,
//	})
//	if err != nil {
//		return err
//	}
//	return selectProvider(services)
//
// Core filters by service access rules using the calling plugin's identity.
// Actual calls also check any required actor permissions. A zero filter
// matches all visible services. Core sorts the results by priority, plugin ID,
// and route ID. If the session did not negotiate service_discover version 1,
// Discover returns UNSUPPORTED.
//
// See [Streaming RPC and discovery].
//
// [Streaming RPC and discovery]: https://alonabot.github.io/en/docs/advanced/services#streaming-rpc-and-discovery
func Discover(ctx context.Context, filter Filter) ([]Descriptor, error) {
	// 1. Query the service catalog after confirming support for discovery.
	session, err := registry.Ready(ctx)
	if err != nil {
		return nil, err
	}
	if err := session.RequireCapability(CapabilityDiscover); err != nil {
		return nil, err
	}

	response, err := registry.CallProtoOn[*pb.ServiceDiscoverRequest, *pb.ServiceDiscoverResponse](ctx, session, wire.ServiceDiscover, &pb.ServiceDiscoverRequest{InputSchemaId: filter.InputSchemaID, InputSchemaVersion: filter.InputSchemaVersion, OutputSchemaId: filter.OutputSchemaID, OutputSchemaVersion: filter.OutputSchemaVersion}, true)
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
