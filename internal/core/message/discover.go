package message

import (
	"context"

	"github.com/AlonaBot/AlonaBot/contracts/adapterops"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/adapter"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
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

	// 1. 确定唯一的查询目标并检查访问权限。
	// 请求没有指定目标时，取 Core 记录的原始调用目标。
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

	// 2. 从这一次实例注册读取声明与运行能力。注册时声明的动作不一定在当前实例上可用。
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

	// 3. 按目标的策略生成 Agent 可见目录。拒绝项隐藏，需确认的项保留；执行时仍须重新检查。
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
		// 会话动作缺少会话或会话类型不匹配时标记为不可用；其余情况下由实际平台调用判断。
		if (target.GetChatId() == "" && d.Scope == pb.ActionScope_ACTION_SCOPE_CHAT) || !adapterops.AllowsChatType(d, target) {
			item.Availability = pb.SupportStatus_SUPPORT_STATUS_UNSUPPORTED
		}
		result.Actions = append(result.Actions, item)
	}

	// 4. 如果读取期间实例被替换，不返回目录。相同实例 ID 不表示这是先前的实例。
	if _, ok := s.adapters.Resolve(ctx, id); !ok {
		return reject(pb.ErrorCode_ERROR_CODE_UNAVAILABLE, "adapter instance changed during discovery")
	}
	return messageQueryResponse(result, nil)
}
