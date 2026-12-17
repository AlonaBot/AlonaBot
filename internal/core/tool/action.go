package tool

import (
	"context"

	"github.com/AlonaBot/AlonaBot/contracts/adapterops"
	"github.com/AlonaBot/AlonaBot/contracts/message"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/wire"
)

const defaultAdapterActionPolicy = pb.ToolPolicy_TOOL_POLICY_ALLOW

// SetAdapterDescriptors 为管理目录绑定当前组件声明，只在服务发布前设置。
func (c *Catalog) SetAdapterDescriptors(describe func(string) *pb.AdapterDescriptor) {
	c.adapterDescriptors = describe
}

// mergeAdapterActions 按同一份 Adapter 声明增加所有可配置的动作，不依赖某个正在运行的 Agent。
func (c *Catalog) mergeAdapterActions(ctx context.Context, entries map[string]ToolPolicyEntry) error {
	if c.adapterDescriptors == nil {
		return nil
	}
	installs, err := c.store.Component.Installs(ctx)
	if err != nil {
		return err
	}
	for _, installed := range installs {
		if installed.Role != component.RoleAdapter || installed.Uninstalled {
			continue
		}
		for _, action := range c.adapterDescriptors(installed.PluginID).GetActions() {
			mergeOperation(entries, installed.PluginID, adapterops.ActionOperation(action.GetName(), action.GetVersion()), defaultAdapterActionPolicy, action.GetEffect())
		}
	}
	return nil
}

// AdapterActionPolicies 读取一次 Profile 和全局策略目录，为该次发现固定完整动作列表的策略。
func (c *Catalog) AdapterActionPolicies(ctx context.Context, caller router.Caller, in *wire.Inbound, target *pb.Target, actions []*pb.ActionDeclaration) (map[*pb.ActionDeclaration]pb.ToolPolicy, *pb.ErrorInfo) {
	if len(actions) == 0 {
		return nil, nil
	}
	provider, safe := c.adapterActionProvider(ctx, caller, target)
	if safe != nil || provider == "" {
		return nil, safe
	}
	view, err := c.adapterActionView(ctx, in, target)
	if err != nil {
		return nil, failure(pb.ErrorCode_ERROR_CODE_INTERNAL, "read action profile: "+err.Error()).Err
	}
	global, err := c.overrides(ctx)
	if err != nil {
		return nil, failure(pb.ErrorCode_ERROR_CODE_INTERNAL, "read action policies: "+err.Error()).Err
	}
	policies := make(map[*pb.ActionDeclaration]pb.ToolPolicy, len(actions))
	for _, action := range actions {
		operation := adapterops.ActionOperation(action.GetName(), action.GetVersion())
		policy, err := view.effective(provider, operation, true, defaultAdapterActionPolicy, func() (pb.ToolPolicy, error) {
			return global[provider+"/"+operation].Override, nil
		})
		if err != nil {
			return nil, failure(pb.ErrorCode_ERROR_CODE_INTERNAL, "read adapter action policy: "+err.Error()).Err
		}
		policies[action] = policy
	}
	return policies, nil
}

// adapterActionProvider 识别可信 Agent Session 所访问的已安装 Adapter；其他调用方不使用 Agent 工具策略。
func (c *Catalog) adapterActionProvider(ctx context.Context, caller router.Caller, target *pb.Target) (string, *pb.ErrorInfo) {
	if c.agent == nil || caller.PluginID == "" || caller.PluginID == router.DebugCallerID {
		return "", nil
	}
	agentID, err := c.agent(ctx)
	if err != nil {
		return "", failure(pb.ErrorCode_ERROR_CODE_INTERNAL, "resolve agent identity: "+err.Error()).Err
	}
	if caller.PluginID != agentID {
		return "", nil
	}
	if plugin, current := c.router.PluginFor(caller); !current || !plugin.Activated() {
		return "", failure(pb.ErrorCode_ERROR_CODE_CANCELLED, "agent session is no longer active").Err
	}
	installs, err := c.store.Component.Installs(ctx)
	if err != nil {
		return "", failure(pb.ErrorCode_ERROR_CODE_INTERNAL, "resolve action provider: "+err.Error()).Err
	}
	for _, installed := range installs {
		if installed.Role == component.RoleAdapter && !installed.Uninstalled && installed.AdapterID == target.GetAdapterId() {
			return installed.PluginID, nil
		}
	}
	return "", failure(pb.ErrorCode_ERROR_CODE_UNAVAILABLE, "action provider is no longer installed").Err
}

// adapterActionView 保留当前会话的可信 Profile，同一调用明确换目标时使用目标的 Profile。
func (c *Catalog) adapterActionView(ctx context.Context, in *wire.Inbound, target *pb.Target) (policySnapshot, error) {
	parent, _ := router.ParentInvocation(in)
	if parent != nil && sameActionProfileTarget(target, parent.DefaultTarget) {
		return c.profileSnapshot(ctx, in)
	}
	profiles, id, err := c.profiles.ToolProfile(ctx, target)
	return policySnapshot{profiles: profiles, id: id}, err
}

// sameActionProfileTarget 核对会话或实例目标是否沿用可信调用上下文。
func sameActionProfileTarget(target, parent *pb.Target) bool {
	if target.GetAdapterInstanceId() != parent.GetAdapterInstanceId() {
		return false
	}
	return target.GetChatId() == "" || message.SessionFromProto(target) == message.SessionFromProto(parent)
}

// adapterActionPolicy 按执行时的当前策略读取精确的动作版本，而不是沿用发现结果。
func (c *Catalog) adapterActionPolicy(ctx context.Context, caller router.Caller, in *wire.Inbound, target *pb.Target, name string, version uint32) (pb.ToolPolicy, *pb.ErrorInfo) {
	provider, safe := c.adapterActionProvider(ctx, caller, target)
	if safe != nil || provider == "" {
		return defaultAdapterActionPolicy, safe
	}
	view, err := c.adapterActionView(ctx, in, target)
	if err != nil {
		return pb.ToolPolicy_TOOL_POLICY_UNSPECIFIED, failure(pb.ErrorCode_ERROR_CODE_INTERNAL, "read action profile: "+err.Error()).Err
	}
	operation := adapterops.ActionOperation(name, version)
	policy, err := view.effective(provider, operation, true, defaultAdapterActionPolicy, func() (pb.ToolPolicy, error) {
		return c.store.Policy.GetTool(ctx, provider, operation)
	})
	if err != nil {
		return pb.ToolPolicy_TOOL_POLICY_UNSPECIFIED, failure(pb.ErrorCode_ERROR_CODE_INTERNAL, "read adapter action policy: "+err.Error()).Err
	}
	return policy, nil
}

// AuthorizeAdapterAction 检查当前策略并使用原调用的可信人和会话确认实际目标及参数。
func (c *Catalog) AuthorizeAdapterAction(ctx context.Context, caller router.Caller, in *wire.Inbound, target *pb.Target, name string, version uint32, arguments string) *pb.ErrorInfo {
	policy, safe := c.adapterActionPolicy(ctx, caller, in, target, name, version)
	if safe != nil {
		return safe
	}
	switch policy {
	case pb.ToolPolicy_TOOL_POLICY_DENY:
		return failure(pb.ErrorCode_ERROR_CODE_PERMISSION_DENIED, "agent profile denies this adapter action").Err
	case pb.ToolPolicy_TOOL_POLICY_CONFIRM:
		parent, ok := router.ParentInvocation(in)
		if !ok {
			return failure(pb.ErrorCode_ERROR_CODE_PERMISSION_DENIED, "adapter action confirmation requires an interactive parent").Err
		}
		title := adapterops.ActionOperation(name, version) + " [" + target.GetAdapterInstanceId()
		if sid := message.SessionFromProto(target); sid != "" {
			title = adapterops.ActionOperation(name, version) + " [" + sid
		}
		title += "]"
		if c.confirmAction == nil {
			return failure(pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, "adapter action confirmation is unavailable").Err
		}
		_, safe := c.confirmAction(ctx, caller, parent, title, arguments, true)
		if safe != nil {
			return safe
		}
		policy, safe = c.adapterActionPolicy(ctx, caller, in, target, name, version)
		if safe != nil {
			return safe
		}
		if policy == pb.ToolPolicy_TOOL_POLICY_DENY {
			return failure(pb.ErrorCode_ERROR_CODE_PERMISSION_DENIED, "agent profile revoked this adapter action").Err
		}
	}
	if ctx.Err() != nil {
		return contextFailure(ctx).Err
	}
	return nil
}
