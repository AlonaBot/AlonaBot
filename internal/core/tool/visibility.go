package tool

import (
	"context"
	"fmt"
	"slices"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/profile"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
	"google.golang.org/protobuf/proto"
)

// visibilityCandidate 将提供方路由与本次目录中的条目关联。
type visibilityCandidate struct {
	routeID string
	entry   *pb.ToolInfo
}

// resolveVisibility 只查询活跃提供方，整批响应通过校验后按请求顺序填写目录。
func (c *Catalog) resolveVisibility(ctx context.Context, parent *router.Invocation, pluginID string, batch []visibilityCandidate) error {
	// 1. 直接取在线绑定，跳过休眠或在当前会话停用的提供方。
	plugin, ok := c.router.Plugin(pluginID)
	if !ok || !plugin.Activated() {
		return nil
	}
	id, enabled, err := c.router.Profile(ctx, pluginID, parent.DefaultTarget)
	if err != nil {
		return fmt.Errorf("resolve provider profile: %w", err)
	}
	if !enabled {
		return nil
	}

	// 2. 继承可信父调用的身份及权限，配置按提供方解析。
	inv := &router.Invocation{PluginID: pluginID, ProfileID: id, Event: parent.Event, DefaultTarget: parent.DefaultTarget,
		Definitions: parent.Definitions, Root: parent.Root, Depth: parent.Depth + 1, Scopes: slices.Clone(parent.Scopes), SendForbidden: parent.SendForbidden,
		CheckingToolVisibility: true, RouteID: wire.ServiceToolVisibility, Chain: append(slices.Clone(parent.Chain), parent.PluginID)}
	trusted := &pb.InvocationContext{Actor: inv.Event.GetActor(), DefaultTarget: inv.DefaultTarget, ChatType: inv.Event.GetChatType(), PluginChain: inv.Chain, Scopes: inv.Scopes, SendForbidden: inv.SendForbidden}
	if id != profile.Default {
		trusted.ProfileId = id
	}
	trusted.ConfigPresetId = c.router.PresetForProfile(ctx, pluginID, id)
	request := &pb.ToolVisibilityRequest{Context: trusted}
	for _, candidate := range batch {
		request.RouteIds = append(request.RouteIds, candidate.routeID)
	}
	encoded, err := proto.Marshal(request)
	if err != nil {
		return fmt.Errorf("encode tool visibility request: %w", err)
	}

	// 3. 绑定判断回调的生命周期，拒绝无法与目录逐项对应的响应。
	defer inv.Begin()()
	deadline, _ := ctx.Deadline()
	response, err := plugin.Call(ctx, wire.Request{Target: wire.ServiceToolVisibility, Attach: inv, Deadline: deadline, Payload: wire.Payload{Encoding: pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF, SchemaID: validate.SchemaID(request), SchemaVersion: schemaVersion, Bytes: encoded}})
	if err != nil {
		return err
	}
	if response.Err != nil {
		return &wire.CallError{ErrorInfo: response.Err}
	}
	result := &pb.ToolVisibilityResponse{}
	payload := response.Payload
	if payload.Encoding != pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF || payload.SchemaID != validate.SchemaID(result) || payload.SchemaVersion != schemaVersion {
		return fmt.Errorf("unexpected tool visibility response schema: %s %q version %d", payload.Encoding, payload.SchemaID, payload.SchemaVersion)
	}
	if err := proto.Unmarshal(payload.Bytes, result); err != nil {
		return fmt.Errorf("decode tool visibility response: %w", err)
	}
	if len(result.AlwaysVisible) != len(batch) {
		return fmt.Errorf("received %d tool visibility results, expected %d", len(result.AlwaysVisible), len(batch))
	}
	for i, candidate := range batch {
		candidate.entry.AlwaysVisible = result.AlwaysVisible[i]
	}
	return nil
}
