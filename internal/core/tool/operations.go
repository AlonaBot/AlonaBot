package tool

import (
	"context"
	"fmt"
	"maps"
	"slices"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/profile"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
)

// syncOperations 校验并发布当前调用方的声明，再持久保存；失败保留旧目录并返回原始原因。
func (c *Catalog) syncOperations(ctx context.Context, caller router.Caller, in *wire.Inbound) wire.Response {
	// 1. 先核对整份声明，避免部分条目生效。
	request := &pb.ToolSyncOperationsRequest{}
	if err := decodeCatalogRequest(in, request); err != nil {
		return wire.Response{Err: err}
	}

	declared := make(map[string]*pb.ToolOperationSpec, len(request.GetOperations()))
	for _, spec := range request.GetOperations() {
		name := spec.GetName()
		if name == "" {
			return failure(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "operation name is required")
		}
		if _, duplicate := declared[name]; duplicate {
			return failure(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, fmt.Sprintf("duplicate operation name %q", name))
		}
		if _, ok := pb.ToolEffect_name[int32(spec.GetEffect())]; !ok {
			return failure(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "unknown tool effect")
		}

		switch spec.GetDefaultPolicy() {
		case pb.ToolPolicy_TOOL_POLICY_UNSPECIFIED:
			spec.DefaultPolicy = pb.ToolPolicy_TOOL_POLICY_ALLOW
		case pb.ToolPolicy_TOOL_POLICY_ALLOW, pb.ToolPolicy_TOOL_POLICY_CONFIRM:
		default:
			return failure(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "operation default policy must be allow or confirm")
		}
		declared[name] = spec
	}

	// 2. 在同一目录锁内核对 Session、发布并持久化，失败时回滚内存目录。
	current, err := c.router.SetOperations(caller, declared, func() error {
		return c.store.Component.ReplaceOperations(ctx, caller.PluginID, request.GetOperations())
	})
	if err != nil {
		return failure(pb.ErrorCode_ERROR_CODE_INTERNAL, "persist operation declarations: "+err.Error())
	}
	if !current {
		return failure(pb.ErrorCode_ERROR_CODE_UNAVAILABLE, "operation provider session is no longer current")
	}

	return toolResponse(&pb.ToolSyncOperationsResponse{})
}

// operationPolicies 返回调用方自身已知操作的生效策略，包含供调用方过滤的 DENY。
func (c *Catalog) operationPolicies(ctx context.Context, caller router.Caller, in *wire.Inbound) wire.Response {
	// 1. 读取可信父调用及策略覆盖；后台请求使用 default。
	if err := decodeCatalogRequest(in, &pb.ToolOperationPoliciesRequest{}); err != nil {
		return wire.Response{Err: err}
	}

	view, err := c.resolveProfilePolicy(ctx, in)
	if err != nil {
		return failure(pb.ErrorCode_ERROR_CODE_INTERNAL, "read profile policies: "+err.Error())
	}
	entries, err := c.overrides(ctx)
	if err != nil {
		return failure(pb.ErrorCode_ERROR_CODE_INTERNAL, "read tool policies: "+err.Error())
	}

	// 2. 汇总自身声明、确认记录和显式覆盖，缺少声明的操作沿用 ALLOW 缺省值。
	pluginID := caller.PluginID
	declared, observed := c.router.Operations(pluginID)
	names := make(map[string]pb.ToolPolicy)
	for name := range observed {
		names[name] = pb.ToolPolicy_TOOL_POLICY_ALLOW
	}
	for _, entry := range entries {
		if entry.PluginID == pluginID {
			names[entry.Service] = pb.ToolPolicy_TOOL_POLICY_ALLOW
		}
	}
	if view.id != profile.Default {
		tools, err := view.profiles.Tools(view.id)
		if err != nil {
			return failure(pb.ErrorCode_ERROR_CODE_INTERNAL, "read profile operation overrides: "+err.Error())
		}

		for _, item := range tools.Items {
			if item.Operation != nil && item.Operation.PluginID == pluginID {
				names[item.Operation.Name] = pb.ToolPolicy_TOOL_POLICY_ALLOW
			}
		}
	}
	for name, spec := range declared {
		names[name] = spec.GetDefaultPolicy()
	}

	// 3. 与工具列表和确认复用同一策略优先级与用户权限校验，再按名字编码。
	parent, _ := router.ParentInvocation(in)
	result := &pb.ToolOperationPoliciesResponse{}
	for _, name := range slices.Sorted(maps.Keys(names)) {
		entry := entries[pluginID+"/"+name]
		if !allowsUser(entry.Permissions, parent) {
			result.Policies = append(result.Policies, &pb.ToolOperationPolicy{Name: name, Policy: pb.ToolPolicy_TOOL_POLICY_DENY})
			continue
		}
		policy, err := view.effective(pluginID, name, true, names[name], func() (pb.ToolPolicy, error) {
			return entry.Override, nil
		})
		if err != nil {
			return failure(pb.ErrorCode_ERROR_CODE_INTERNAL, "read operation policy: "+err.Error())
		}

		result.Policies = append(result.Policies, &pb.ToolOperationPolicy{Name: name, Policy: policy})
	}

	return toolResponse(result)
}
