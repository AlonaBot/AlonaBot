package message

import (
	"context"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/adapter"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/wire"
)

// instanceCatalog 分别提供冻结声明、发送格式与当前实例支持的动作。
// 不查询平台发起者的实时权限，声明和实例状态都不是动作授权。
type instanceCatalog interface {
	adapter.MessageDescriber
	adapter.OperationCatalog
	Discover(context.Context) (*pb.AdapterDescriptor, *pb.ErrorInfo)
}

// Discover 在父调用期限内返回 caller 已准入的单个实例目录。
// in 可以显式指定会话或账号实例，均不指定时从可信父调用取得目标；不提供跨账号枚举。
// 目录保留声明、实例支持和目标可用性的区别。Agent 的拒绝项不返回，确认项保留策略；
// 实例代次已变更或查询失败时返回安全错误，不返回旧目录或部分目录。
func (s *Service) Discover(ctx context.Context, caller router.Caller, in *wire.Inbound) wire.Response {
	// 1. 绑定请求期限，核对请求只有一个可解析的目标选择。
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

	// 2. 从可信父调用补足缺省目标；固定实例代次后再做会话或账号准入。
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

	// 3. 在同一个实例代次下读取冻结声明与当前能力，不能用声明推断实例支持。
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

	// 4. 一次读取该目标的 Agent 策略；发现只暴露当前可见项，确认与其他准入留到执行。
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
		// 只对缺少会话的会话动作明确标记不可用；其他目标可用性未知，不承诺平台放行。
		if target.GetChatId() == "" && d.Scope == pb.ActionScope_ACTION_SCOPE_CHAT {
			item.Availability = pb.SupportStatus_SUPPORT_STATUS_UNSUPPORTED
		}
		result.Actions = append(result.Actions, item)
	}

	// 5. 查询期间实例可能被替换，即使身份字符串相同也不返回旧目录。
	if _, ok := s.adapters.Resolve(ctx, id); !ok {
		return reject(pb.ErrorCode_ERROR_CODE_UNAVAILABLE, "adapter instance changed during discovery")
	}
	return messageQueryResponse(result, nil)
}
