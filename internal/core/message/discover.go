package message

import (
	"context"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/adapter"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/wire"
)

// instanceCatalog 提供 Adapter 注册时提交的定义，以及它现在支持的格式和动作。
// 目录不检查用户在平台上的当前权限，不能当作执行许可。
type instanceCatalog interface {
	adapter.MessageDescriber
	adapter.OperationCatalog
	Discover(context.Context) (*pb.AdapterDescriptor, *pb.ErrorInfo)
}

// Discover 返回 caller 有权查阅的单个 Adapter 实例目录。
// in 可以指定会话或账号实例。不指定时，使用触发本次调用的默认目标。
// 对 Agent 隐藏被拒绝的动作，并标出哪些动作执行前需要确认。
// 查询失败或实例被替换时只返回错误，不返回旧目录或部分结果。
func (s *Service) Discover(ctx context.Context, caller router.Caller, in *wire.Inbound) wire.Response {
	// 1. 设置查询期限；请求不能同时指定会话和实例。
	ctx, cancel := s.requestContext(ctx, in)
	defer cancel()
	req := &pb.AdapterDiscoverRequest{}
	if safe := decodeMessageQuery(in, req); safe != nil {
		return wire.Response{Err: safe}
	}
	reject := func(code pb.ErrorCode, reason string) wire.Response {
		return wire.Response{Err: &pb.ErrorInfo{Code: code, SafeMessage: reason}}
	}
	if req.To != nil && req.AdapterInstanceId != "" {
		return reject(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "select a chat or an account, not both")
	}

	// 2. 选定实例，并检查调用方能否访问请求中的会话或实例。
	// 没有显式目标时，只使用 Core 在原始调用中记录的目标。
	parent, _ := router.ParentInvocation(in)
	if parent != nil && parent.SendForbidden {
		return reject(pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, "platform actions are forbidden in outbound hooks")
	}
	if req.To == nil && req.AdapterInstanceId == "" && parent != nil {
		req.To = parent.DefaultTarget
		if req.To == nil {
			req.AdapterInstanceId = parent.Event.GetAdapterInstanceId()
		}
	}
	id := req.AdapterInstanceId
	if req.To != nil {
		id = req.To.GetAdapterInstanceId()
	}
	if id == "" {
		return reject(pb.ErrorCode_ERROR_CODE_NO_DEFAULT_TARGET, "no default adapter identity")
	}
	ctx, instance, found := s.adapters.Pin(ctx, id)
	var target *pb.Target
	if req.To != nil {
		var safe *pb.ErrorInfo
		target, _, safe = s.resolveTarget(ctx, caller, parent, req.To)
		if safe != nil {
			return wire.Response{Err: safe}
		}
	} else {
		if safe := s.policy.CheckInstance(ctx, caller.PluginID, parent, id); safe != nil {
			return wire.Response{Err: safe}
		}
		if found {
			target = &pb.Target{AdapterId: instance.AdapterID(), AdapterInstanceId: id, AccountId: instance.AccountID()}
		}
	}
	if !found {
		return reject(pb.ErrorCode_ERROR_CODE_UNAVAILABLE, "adapter instance is unavailable")
	}
	catalog, ok := instance.(instanceCatalog)
	if !ok {
		return reject(pb.ErrorCode_ERROR_CODE_UNSUPPORTED, "adapter instance does not expose a catalog")
	}

	// 3. 向同一个实例读取注册定义和当前支持的格式、动作。
	// 注册时声明过的动作，不一定能在当前实例上运行。
	descriptor, safe := catalog.Discover(ctx)
	if safe != nil {
		return wire.Response{Err: safe}
	}
	formats, safe := catalog.DescribeMessage(ctx)
	if safe != nil {
		return wire.Response{Err: safe}
	}
	operations, err := catalog.Operations(ctx)
	if err != nil {
		return reject(wire.CodeOf(err), "adapter operation catalog is unavailable")
	}
	type key struct {
		name    string
		version uint32
	}
	active := make(map[key]bool, len(operations.Operations))
	for _, op := range operations.Operations {
		active[key{op.Name, op.Version}] = true
	}
	result := &pb.AdapterDiscoverResponse{Target: target, RegistryEpoch: adapter.PinnedEpoch(ctx), Messages: formats, Events: descriptor.Events, Permissions: descriptor.Permissions, Extensions: descriptor.Extensions}

	// 4. 按目标的 Profile 筛掉 Agent 被禁止的动作。
	// 这里只标记哪些动作需要确认；真正提交动作前才向用户询问。
	var policies map[*pb.ActionDeclaration]pb.ToolPolicy
	if s.adapterActionPolicies != nil {
		policies, safe = s.adapterActionPolicies(ctx, caller, in, target, descriptor.Actions)
		if safe != nil {
			return wire.Response{Err: safe}
		}
	}
	for _, d := range descriptor.Actions {
		policy := pb.ToolPolicy_TOOL_POLICY_ALLOW
		if policies != nil {
			policy = policies[d]
			if policy == pb.ToolPolicy_TOOL_POLICY_DENY {
				continue
			}
		}
		item := &pb.DiscoveredAction{Declaration: d, Policy: policy, Support: pb.SupportStatus_SUPPORT_STATUS_UNSUPPORTED}
		if active[key{d.Name, d.Version}] {
			item.Support = pb.SupportStatus_SUPPORT_STATUS_SUPPORTED
		}
		// 如果动作必须指定会话，而请求没有会话，就标记为不可用。
		// 其余情况下保持未知，由实际平台调用判断。
		if target.GetChatId() == "" && d.Scope == pb.ActionScope_ACTION_SCOPE_CHAT {
			item.Availability = pb.SupportStatus_SUPPORT_STATUS_UNSUPPORTED
		}
		result.Actions = append(result.Actions, item)
	}

	// 5. 返回前确认实例没有被替换。即使实例 ID 没变，也不能返回旧目录。
	if _, ok := s.adapters.Resolve(ctx, id); !ok {
		return reject(pb.ErrorCode_ERROR_CODE_UNAVAILABLE, "adapter instance changed during discovery")
	}
	return messageQueryResponse(result, nil)
}
