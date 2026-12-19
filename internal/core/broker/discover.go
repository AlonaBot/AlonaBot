package broker

import (
	"cmp"
	"context"
	"fmt"
	"slices"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"google.golang.org/protobuf/proto"
)

// Register 将服务扩展登记到现有固定服务分流器。
func (b *Broker) Register(m *router.Mux) {
	m.Handle(wire.ServiceDiscover, b.discover)
	m.HandleResult(wire.ServiceStreamCall, b.streamCall)
	m.Handle(wire.ServiceStreamEmit, b.streamEmit)
}

// requireCapability 要求调用方仍是已激活 Session，且已协商 name 的服务扩展版本。
func (b *Broker) requireCapability(c router.Caller, name string) *pb.ErrorInfo {
	p, ok := b.router.PluginFor(c)
	if !ok || !p.Activated() {
		return &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_UNAVAILABLE, SafeMessage: "caller session is no longer active"}
	}

	if !b.router.SupportsCapability(c, name, validate.ServiceCapabilityVersion) {
		return &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_UNSUPPORTED, SafeMessage: fmt.Sprintf("protocol capability %s@%d is not negotiated", name, validate.ServiceCapabilityVersion)}
	}
	return nil
}

// decodePayload 按 message 的 Schema 校验并解码固定服务的 Protobuf 载荷。
func decodePayload(in *wire.Inbound, message proto.Message) *pb.ErrorInfo {
	if in.Payload.Encoding != pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF || in.Payload.SchemaID != validate.SchemaID(message) || in.Payload.SchemaVersion != invocationSchemaVersion {
		return &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, SafeMessage: "unexpected service request encoding or schema"}
	}

	if err := proto.Unmarshal(in.Payload.Bytes, message); err != nil {
		return &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, SafeMessage: "decode service payload: " + err.Error()}
	}
	return nil
}

// encodePayload 将 message 编码为固定服务的 Protobuf 载荷。
func encodePayload(message proto.Message) wire.Response {
	encoded, err := proto.Marshal(message)
	if err != nil {
		return failure(pb.ErrorCode_ERROR_CODE_INTERNAL, "encode service payload: "+err.Error())
	}

	return wire.Response{Payload: wire.Payload{Encoding: pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF, SchemaID: validate.SchemaID(message), SchemaVersion: invocationSchemaVersion, Bytes: encoded}}
}

// discover 处理 core.service.discover：返回调用方可调用、且符合请求中输入输出 Schema 过滤条件的服务，
// 过滤字段为空或 0 时不限制；结果包含可唤醒的休眠插件，查询不唤醒它们，按 priority、plugin_id、route_id 升序排列。
// 调用方 Session 已失效时返回 UNAVAILABLE，未协商 service_discover 时返回 UNSUPPORTED，
// 载荷编码或 Schema 不符时返回 INVALID_ARGUMENT，解析 Agent 身份失败时返回 INTERNAL。
func (b *Broker) discover(ctx context.Context, c router.Caller, in *wire.Inbound) wire.Response {
	// 1. 调用方须已协商服务发现能力；请求按 ServiceDiscoverRequest 解码。
	if err := b.requireCapability(c, validate.CapabilityServiceDiscover); err != nil {
		return wire.Response{Err: err}
	}
	request := &pb.ServiceDiscoverRequest{}
	if err := decodePayload(in, request); err != nil {
		return wire.Response{Err: err}
	}

	// 2. 遍历服务声明副本（含可唤醒的休眠插件，不触发唤醒），先按请求的输入、输出 Schema 过滤，
	// 再用与真实服务调用相同的 [Broker.callable] 去掉调用方无权调用的服务。
	response := &pb.ServiceDiscoverResponse{}
	for id, routes := range b.router.CallableRoutes(pb.RouteKind_ROUTE_KIND_SERVICE) {
		for _, route := range routes {
			if request.GetInputSchemaId() != "" && route.GetInputSchemaId() != request.GetInputSchemaId() ||
				request.GetInputSchemaVersion() != 0 && route.GetInputSchemaVersion() != request.GetInputSchemaVersion() ||
				request.GetOutputSchemaId() != "" && route.GetOutputSchemaId() != request.GetOutputSchemaId() ||
				request.GetOutputSchemaVersion() != 0 && route.GetOutputSchemaVersion() != request.GetOutputSchemaVersion() {
				continue
			}
			if taskManagementService(id, route.GetService().GetServiceName()) {
				continue
			}
			allowed, err := b.callable(ctx, route.GetService(), c.PluginID, id)
			if err != nil {
				return wire.Response{Err: err}
			}
			if allowed {
				response.Services = append(response.Services, &pb.ServiceDescriptor{Target: id + "/" + route.GetService().GetServiceName(), PluginId: id, Route: route})
			}
		}
	}

	// 3. 按 priority、plugin_id、route_id 排序，任何调用方看到的顺序都相同。
	slices.SortFunc(response.Services, func(a, b *pb.ServiceDescriptor) int {
		return cmp.Or(cmp.Compare(a.GetRoute().GetPriority(), b.GetRoute().GetPriority()), cmp.Compare(a.GetPluginId(), b.GetPluginId()), cmp.Compare(a.GetRoute().GetRouteId(), b.GetRoute().GetRouteId()))
	})

	return encodePayload(response)
}
