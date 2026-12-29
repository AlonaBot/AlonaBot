package router

import (
	"context"
	"fmt"
	"slices"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
	"google.golang.org/protobuf/proto"
)

// listAvailability 为同一组件的目录候选持有一次唤醒租约，并核对每条路由与当前声明一致。
func (r *Router) listAvailability(ctx context.Context, parent *Invocation, batch []candidate) ([]bool, error) {
	if r.ensureActive != nil {
		release, err := r.ensureActive(ctx, batch[0].pluginID, int64(proto.Size(parent.Event)))
		if err != nil {
			return nil, err
		}
		defer release()
	}
	for i := range batch {
		if err := r.refreshWokenCandidate(&batch[i]); err != nil {
			return nil, err
		}
	}
	return r.queryAvailability(ctx, parent, batch)
}

// queryAvailability 按候选顺序查询同一组件，目录与实际派发各自读取当前状态。
func (r *Router) queryAvailability(ctx context.Context, parent *Invocation, batch []candidate) ([]bool, error) {
	// 1. 从可信父调用继承身份与目标，配置取命令提供方的生效 Profile。
	first := batch[0]
	inv := &Invocation{PluginID: first.pluginID, ProfileID: first.profileID, Event: parent.Event, DefaultTarget: parent.DefaultTarget,
		CheckingToolVisibility: parent.CheckingToolVisibility,
		Definitions:            parent.Definitions, Root: parent.Root, Depth: parent.Depth + 1, Scopes: slices.Clone(parent.Scopes), SendForbidden: parent.SendForbidden,
		checkingAvailability: true, RouteID: wire.ServiceCommandAvailability}
	if parent.PluginID != "" {
		inv.Chain = append(slices.Clone(parent.Chain), parent.PluginID)
	}
	request := &pb.CommandAvailabilityRequest{Context: &pb.InvocationContext{Actor: inv.Event.GetActor(), DefaultTarget: inv.DefaultTarget,
		ChatType: inv.Event.GetChatType(), ProfileId: encodedProfile(inv.ProfileID), ConfigPresetId: r.PresetForProfile(ctx, first.pluginID, inv.ProfileID), PluginChain: inv.Chain, Scopes: inv.Scopes, SendForbidden: inv.SendForbidden}}
	for _, c := range batch {
		request.RouteIds = append(request.RouteIds, c.route.GetRouteId())
	}
	encoded, err := proto.Marshal(request)
	if err != nil {
		return nil, fmt.Errorf("encode command availability: %w", err)
	}

	// 2. 按协议校验完整响应，缺失的结果和错误均使整批失败。
	defer inv.Begin()()
	deadline, _ := ctx.Deadline()
	response, err := first.plugin.Call(ctx, wire.Request{Target: wire.ServiceCommandAvailability, Attach: inv, Deadline: deadline,
		Payload: wire.Payload{Encoding: pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF, SchemaID: validate.SchemaID(request), SchemaVersion: handlerSchemaVersion, Bytes: encoded}})
	if err != nil {
		return nil, err
	}
	if response.Err != nil {
		return nil, &wire.CallError{ErrorInfo: response.Err}
	}
	result := &pb.CommandAvailabilityResponse{}
	payload := response.Payload
	if payload.Encoding != pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF || payload.SchemaID != validate.SchemaID(result) || payload.SchemaVersion != handlerSchemaVersion {
		return nil, fmt.Errorf("invalid command availability schema from %s", first.pluginID)
	}
	if err := proto.Unmarshal(payload.Bytes, result); err != nil {
		return nil, fmt.Errorf("decode command availability from %s: %w", first.pluginID, err)
	}
	if len(result.Available) != len(batch) {
		return nil, fmt.Errorf("received %d command availability results from %s, expected %d", len(result.Available), first.pluginID, len(batch))
	}
	return result.Available, nil
}
