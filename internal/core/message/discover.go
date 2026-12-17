package message

import (
	"context"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/adapter"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/wire"
)

// instanceCatalog 将冻结声明和本次运行的发送能力分开，不能把声明当成实时授权。
type instanceCatalog interface {
	adapter.MessageDescriber
	adapter.OperationCatalog
	Discover(context.Context) (*pb.AdapterDescriptor, *pb.ErrorInfo)
}

// Discover 只暴露当前调用者有权访问的一个实例，不提供跨账号枚举。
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

	// 1. 固定入口代次，按可信父调用选择会话或账号。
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

	// 2. 声明不等于实例支持；运行中接口由原 Session 的实例代次复核。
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
		// 未查询平台权限，不能把未知的目标状态当成支持。
		if target.GetChatId() == "" && d.Scope == pb.ActionScope_ACTION_SCOPE_CHAT {
			item.Availability = pb.SupportStatus_SUPPORT_STATUS_UNSUPPORTED
		}
		result.Actions = append(result.Actions, item)
	}

	// 3. 查询期间实例撤销或重建，即使身份字符串相同，也不能返回旧目录。
	if _, ok := s.adapters.Resolve(ctx, id); !ok {
		return reject(pb.ErrorCode_ERROR_CODE_UNAVAILABLE, "adapter instance changed during discovery")
	}
	return messageQueryResponse(result, nil)
}
