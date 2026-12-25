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

// defaultAdapterActionPolicy 是平台动作没有策略覆盖时使用的默认值。
const defaultAdapterActionPolicy = pb.ToolPolicy_TOOL_POLICY_ALLOW

// SetAdapterDescriptors 在服务发布前绑定只读的 Adapter 声明查询。
// describe 接收已安装组件 ID；返回 nil 表示没有在线声明，不删除该组件已有的策略覆盖。
func (c *Catalog) SetAdapterDescriptors(describe func(string) *pb.AdapterDescriptor) {
	c.adapterDescriptors = describe
}

// mergeAdapterActions 将在线 Adapter 注册过的动作加入 entries，按组件 ID 和限定动作名合并。
// 这一步不调用平台，Agent 未启动也可以查看目录。
// 如果某个动作没有在线声明，之前保存的覆盖仍保留。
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
			mergeOperation(entries, installed.PluginID, adapterops.ActionOperation(action.GetName()), defaultAdapterActionPolicy, action.GetEffect())
		}
	}
	return nil
}

// AdapterActionPolicies 为 Agent 查询 target 的动作目录时读取 actions 的策略。
// 消息服务已经检查了 target，in 提供触发本次查询的原始调用。
// 如果调用方不是 Agent，或没有动作可查，返回 nil、nil。
// 返回的映射以动作声明指针为键，保留允许、确认和拒绝项。读取失败时不返回部分结果。
func (c *Catalog) AdapterActionPolicies(ctx context.Context, caller router.Caller, in *wire.Inbound, target *pb.Target, actions []*pb.ActionDeclaration) (map[*pb.ActionDeclaration]pb.ToolPolicy, *pb.ErrorInfo) {
	if len(actions) == 0 {
		return nil, nil
	}
	provider, safe := c.adapterActionProvider(ctx, caller, target)
	if safe != nil || provider == "" {
		return nil, safe
	}

	// 1. 为这次 Agent 目录查询各读取一次目标 Profile 和全局覆盖。
	// 整份目录都用这两份设置，不为每个动作重新读取。
	view, err := c.adapterActionView(ctx, in, target)
	if err != nil {
		return nil, failure(pb.ErrorCode_ERROR_CODE_INTERNAL, "read action profile: "+err.Error()).Err
	}
	global, err := c.overrides(ctx)
	if err != nil {
		return nil, failure(pb.ErrorCode_ERROR_CODE_INTERNAL, "read action policies: "+err.Error()).Err
	}

	// 2. 按动作名查找每条声明的策略与用户权限。保留拒绝项，让上层目录服务筛选，不在这里执行任何动作。
	parent, _ := router.ParentInvocation(in)
	policies := make(map[*pb.ActionDeclaration]pb.ToolPolicy, len(actions))
	for _, action := range actions {
		operation := adapterops.ActionOperation(action.GetName())
		entry := global[provider+"/"+operation]
		if !allowsUser(entry.Permissions, parent) {
			policies[action] = pb.ToolPolicy_TOOL_POLICY_DENY
			continue
		}
		policy, err := view.effective(provider, operation, true, defaultAdapterActionPolicy, func() (pb.ToolPolicy, error) {
			return entry.Override, nil
		})
		if err != nil {
			return nil, failure(pb.ErrorCode_ERROR_CODE_INTERNAL, "read adapter action policy: "+err.Error()).Err
		}
		policies[action] = policy
	}
	return policies, nil
}

// adapterActionProvider 找到 target 所属 Adapter 的安装 ID，供 Agent 读取动作策略。
// 调试和普通插件返回空 ID，不报错。旧 Agent 连接返回 CANCELLED。
// Adapter 已卸载时返回 UNAVAILABLE。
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

	// 策略属于已安装的 Adapter 组件，不能从请求的动作名或实例别名猜测。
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

// adapterActionView 为将要查询或调用的目标读取 Profile。
// 目标未变时，用 Core 已为原始调用选好的 Profile。
// 如果 Agent 改选了其他目标，就重新查找，不能沿用原会话的策略。
func (c *Catalog) adapterActionView(ctx context.Context, in *wire.Inbound, target *pb.Target) (policySnapshot, error) {
	parent, _ := router.ParentInvocation(in)
	if parent != nil && sameActionProfileTarget(target, parent.DefaultTarget) {
		return c.profileSnapshot(ctx, in)
	}
	profiles, id, err := c.profiles.ToolProfile(ctx, target)
	return policySnapshot{profiles: profiles, id: id}, err
}

// sameActionProfileTarget 报告 target 能否沿用父调用的 Profile。
// 账号目标只比较实例 ID。会话目标比较完整 SID，避免将同一实例的群聊、私聊或话题当成同一目标。
func sameActionProfileTarget(target, parent *pb.Target) bool {
	if target.GetAdapterInstanceId() != parent.GetAdapterInstanceId() {
		return false
	}
	return target.GetChatId() == "" || message.SessionFromProto(target) == message.SessionFromProto(parent)
}

// adapterActionPolicy 为本次动作调用选出允许、确认或拒绝。
// name 是动作限定名。普通插件不读取 Agent 策略。
func (c *Catalog) adapterActionPolicy(ctx context.Context, caller router.Caller, in *wire.Inbound, target *pb.Target, name string) (pb.ToolPolicy, *pb.ErrorInfo) {
	provider, safe := c.adapterActionProvider(ctx, caller, target)
	if safe != nil || provider == "" {
		return defaultAdapterActionPolicy, safe
	}

	view, err := c.adapterActionView(ctx, in, target)
	if err != nil {
		return pb.ToolPolicy_TOOL_POLICY_UNSPECIFIED, failure(pb.ErrorCode_ERROR_CODE_INTERNAL, "read action profile: "+err.Error()).Err
	}

	// 按全局用户权限与目标 Profile、全局覆盖、默认值的顺序查找这个动作的策略。
	operation := adapterops.ActionOperation(name)
	rule, err := c.toolRule(ctx, provider, operation)
	if err != nil {
		return pb.ToolPolicy_TOOL_POLICY_UNSPECIFIED, failure(pb.ErrorCode_ERROR_CODE_INTERNAL, "read adapter action policy: "+err.Error()).Err
	}
	parent, _ := router.ParentInvocation(in)
	if !allowsUser(rule.Permissions, parent) {
		return pb.ToolPolicy_TOOL_POLICY_DENY, nil
	}
	policy, err := view.effective(provider, operation, true, defaultAdapterActionPolicy, func() (pb.ToolPolicy, error) {
		return rule.Policy, nil
	})
	if err != nil {
		return pb.ToolPolicy_TOOL_POLICY_UNSPECIFIED, failure(pb.ErrorCode_ERROR_CODE_INTERNAL, "read adapter action policy: "+err.Error()).Err
	}
	return policy, nil
}

// AuthorizeAdapterAction 检查 Agent 现在能否在 target 上执行 name 指定的动作。
// 如果需要确认，从 in 取得原始会话，把 arguments 中的原始 JSON 展示给用户。
// 用户拒绝、无法确认、确认期间权限被收回或调用结束时，返回错误。
// 返回 nil 只表示策略检查通过。调用方仍须检查目标权限和实例是否被替换，再提交动作。
func (c *Catalog) AuthorizeAdapterAction(ctx context.Context, caller router.Caller, in *wire.Inbound, target *pb.Target, name, arguments string) *pb.ErrorInfo {
	// 1. 读取目标的当前策略。若策略拒绝就返回，不能沿用查目录时的结果。
	policy, safe := c.adapterActionPolicy(ctx, caller, in, target, name)
	if safe != nil {
		return safe
	}

	switch policy {
	case pb.ToolPolicy_TOOL_POLICY_DENY:
		return failure(pb.ErrorCode_ERROR_CODE_PERMISSION_DENIED, "agent profile denies this adapter action").Err
	case pb.ToolPolicy_TOOL_POLICY_CONFIRM:
		// 2. 向原会话中的用户确认本次目标和原始参数。
		parent, ok := router.ParentInvocation(in)
		if !ok {
			return failure(pb.ErrorCode_ERROR_CODE_PERMISSION_DENIED, "adapter action confirmation requires an interactive parent").Err
		}
		title := adapterops.ActionOperation(name) + " [" + target.GetAdapterInstanceId()
		if sid := message.SessionFromProto(target); sid != "" {
			title = adapterops.ActionOperation(name) + " [" + sid
		}
		title += "]"
		if c.confirmAction == nil {
			return failure(pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, "adapter action confirmation is unavailable").Err
		}
		_, safe := c.confirmAction(ctx, caller, parent, title, arguments, true)
		if safe != nil {
			return safe
		}

		// 3. 用户同意后重新读取同一动作的策略。等待期间如果改为拒绝，同意也不能放行。
		policy, safe = c.adapterActionPolicy(ctx, caller, in, target, name)
		if safe != nil {
			return safe
		}
		if policy == pb.ToolPolicy_TOOL_POLICY_DENY {
			return failure(pb.ErrorCode_ERROR_CODE_PERMISSION_DENIED, "agent profile revoked this adapter action").Err
		}
	}

	// 父调用已经结束时，即使刚取得同意也不能继续。
	if ctx.Err() != nil {
		return contextFailure(ctx).Err
	}
	return nil
}
