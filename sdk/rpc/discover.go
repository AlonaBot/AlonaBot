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
	// CapabilityRoleAccess 标识 allowlist 中的角色别名授权。
	CapabilityRoleAccess = validate.CapabilityServiceRoleAccess
	// CapabilityReentrant 标识受控回调重入。
	CapabilityReentrant = validate.CapabilityServiceReentrant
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

// Descriptor 保留完整目标、身份及原始注册声明，包含 priority、编码、Schema、重入、可选与增量信息。
type Descriptor struct {
	Target              string
	PluginID            string
	RouteID             string
	Priority            int32
	Encoding            pb.PayloadEncoding
	InputSchemaID       string
	InputSchemaVersion  uint32
	OutputSchemaID      string
	OutputSchemaVersion uint32
	DeltaSchemaID       string
	DeltaSchemaVersion  uint32
	Reentrant           bool
	Optional            bool // 声明调用级错误时可被调用方跳过，见 [Builder.Optional]。
}

// Discover 按当前调用身份与 Schema 查询服务，含可唤醒快照且不触发唤醒。
// Core 按优先级、插件 ID 和路由 ID 升序返回。
func Discover(ctx context.Context, filter Filter) ([]Descriptor, error) {
	// 1. 通过协商能力查询 Core 保存的服务描述。
	if err := registry.RequireCapability(ctx, CapabilityDiscover); err != nil {
		return nil, err
	}

	response, err := registry.Proto[*pb.ServiceDiscoverRequest, *pb.ServiceDiscoverResponse](wire.ServiceDiscover).Call(ctx, &pb.ServiceDiscoverRequest{InputSchemaId: filter.InputSchemaID, InputSchemaVersion: filter.InputSchemaVersion, OutputSchemaId: filter.OutputSchemaID, OutputSchemaVersion: filter.OutputSchemaVersion})
	if err != nil {
		return nil, err
	}

	// 2. 保留 Core 排序与调用方所需的登记字段。
	result := make([]Descriptor, 0, len(response.GetServices()))
	for _, item := range response.GetServices() {
		route := item.GetRoute()
		service := route.GetService()
		result = append(result, Descriptor{
			Target: item.GetTarget(), PluginID: item.GetPluginId(), RouteID: route.GetRouteId(),
			Priority: route.GetPriority(), Encoding: service.GetEncoding(),
			InputSchemaID: route.GetInputSchemaId(), InputSchemaVersion: route.GetInputSchemaVersion(),
			OutputSchemaID: route.GetOutputSchemaId(), OutputSchemaVersion: route.GetOutputSchemaVersion(),
			DeltaSchemaID: service.GetDeltaSchemaId(), DeltaSchemaVersion: service.GetDeltaSchemaVersion(),
			Reentrant: service.GetReentrant(), Optional: service.GetOptional(),
		})
	}

	return result, nil
}
