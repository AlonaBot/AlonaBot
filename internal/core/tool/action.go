package tool

import (
	"context"

	"github.com/AlonaBot/AlonaBot/contracts/adapterops"
	"github.com/AlonaBot/AlonaBot/contracts/message"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/permission"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
	"google.golang.org/protobuf/proto"
)

// defaultActionPolicy 返回平台动作没有策略覆盖时使用的默认值。
// 只有声明为只读的动作默认允许；未标注副作用的动作按可能改动内容处理。
func defaultActionPolicy(action *pb.ActionDeclaration) pb.ToolPolicy {
	if action.GetEffect() == pb.ToolEffect_TOOL_EFFECT_READ_ONLY {
		return pb.ToolPolicy_TOOL_POLICY_ALLOW
	}
	return pb.ToolPolicy_TOOL_POLICY_DENY
}

// SetAdapterDescriptors 在服务发布前绑定只读的 Adapter 声明查询。
// describe 接收已安装组件 ID；返回 nil 表示没有在线声明，不删除该组件已有的策略覆盖。
func (c *Catalog) SetAdapterDescriptors(describe func(string) *pb.AdapterDescriptor) {
	c.adapterDescriptors = describe
}

// mergeAdapterActions 将在线 Adapter 注册过的动作加入 entries，按组件 ID 和限定动作名合并。
// 同名动作有多个版本时，目录行显示最严格的默认策略和全部版本声明的权限；执行时按实际版本判断。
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
			operation := adapterops.ActionOperation(action.GetName())
			fallback := defaultActionPolicy(action)
			mergeOperation(entries, installed.PluginID, operation, action.GetDescription(), fallback, action.GetEffect())

			key := installed.PluginID + "/" + operation
			entry := entries[key]
			if fallback == pb.ToolPolicy_TOOL_POLICY_DENY {
				entry.Default = fallback
			}
			declared := permission.ExtractUser(action.GetPermission())
			if entry.DeclaredPermission != nil && !proto.Equal(entry.DeclaredPermission, declared) {
				declared = permission.ExtractUser(&pb.Permission{Node: &pb.Permission_All{All: &pb.PermissionGroup{
					Children: []*pb.Permission{entry.DeclaredPermission, declared},
				}}})
			}
			entry.DeclaredPermission = declared
			entries[key] = entry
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
	if !sameOriginInstance(parent, target) {
		for _, action := range actions {
			policies[action] = pb.ToolPolicy_TOOL_POLICY_DENY
		}
		return policies, nil
	}
	for _, action := range actions {
		if !adapterops.AllowsChatType(action, target) {
			policies[action] = pb.ToolPolicy_TOOL_POLICY_DENY
			continue
		}
		operation := adapterops.ActionOperation(action.GetName())
		entry := global[provider+"/"+operation]
		if !allowsActionUser(action, entry.Permissions, parent, target) {
			policies[action] = pb.ToolPolicy_TOOL_POLICY_DENY
			continue
		}
		policy, err := view.effective(provider, operation, true, defaultActionPolicy(action), func() (pb.ToolPolicy, error) {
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
func (c *Catalog) adapterActionView(ctx context.Context, in *wire.Inbound, target *pb.Target) (profilePolicy, error) {
	parent, _ := router.ParentInvocation(in)
	if parent != nil && sameActionProfileTarget(target, parent.DefaultTarget) {
		return c.resolveProfilePolicy(ctx, in)
	}
	profiles, id, err := c.profiles.ToolProfile(ctx, target)
	return profilePolicy{profiles: profiles, id: id}, err
}

// sameActionProfileTarget 报告 target 能否沿用父调用的 Profile。
// 账号目标只比较实例 ID。会话目标比较完整 SID，避免将同一实例的群聊、私聊或话题当成同一目标。
func sameActionProfileTarget(target, parent *pb.Target) bool {
	if target.GetAdapterInstanceId() != parent.GetAdapterInstanceId() {
		return false
	}
	return target.GetChatId() == "" || message.SessionFromProto(target) == message.SessionFromProto(parent)
}

// originInstanceID 从可信父调用提取触发本次事件的原始 Adapter 实例 ID；无父事件时返回空串。
func originInstanceID(parent *router.Invocation) string {
	if parent == nil {
		return ""
	}
	if id := parent.Event.GetAdapterInstanceId(); id != "" {
		return id
	}
	return parent.DefaultTarget.GetAdapterInstanceId()
}

// sameOriginInstance 报告在途聊天事件中的 Agent 是否仍在触发事件的同一 Adapter 实例内操作。
// 无父事件（例如定时任务按显式目标发起调用）时返回 true，交由目标策略检查。
func sameOriginInstance(parent *router.Invocation, target *pb.Target) bool {
	origin := originInstanceID(parent)
	return origin == "" || target.GetAdapterInstanceId() == origin
}

// allowsActionUser 检查触发调用的用户能否对 target 执行 action：须同时满足声明的权限和管理员附加的权限 extra。
// 平台权限只在事件所属会话内成立，目标是其他会话或账号时只保留 Core 计算的权限，
// 否则某个群的管理员可以让 Agent 管理其他群。没有可信用户时，只放行不限制用户的动作。
func allowsActionUser(action *pb.ActionDeclaration, extra []string, parent *router.Invocation, target *pb.Target) bool {
	var granted []string
	if parent != nil {
		granted = parent.Event.GetActor().GetPermissions()
		origin := parent.Event.GetTarget()
		if target.GetChatId() == "" || target.GetAdapterInstanceId() != origin.GetAdapterInstanceId() || target.GetChatId() != origin.GetChatId() {
			granted = permission.CoreGranted(granted)
		}
	}
	return permission.User(permission.RestrictUser(action.GetPermission(), extra), granted)
}

// adapterActionPolicy 为本次动作调用选出允许、确认或拒绝。普通插件不读取 Agent 策略，始终允许。
func (c *Catalog) adapterActionPolicy(ctx context.Context, caller router.Caller, in *wire.Inbound, target *pb.Target, action *pb.ActionDeclaration) (pb.ToolPolicy, *pb.ErrorInfo) {
	provider, safe := c.adapterActionProvider(ctx, caller, target)
	if safe != nil || provider == "" {
		return pb.ToolPolicy_TOOL_POLICY_ALLOW, safe
	}

	view, err := c.adapterActionView(ctx, in, target)
	if err != nil {
		return pb.ToolPolicy_TOOL_POLICY_UNSPECIFIED, failure(pb.ErrorCode_ERROR_CODE_INTERNAL, "read action profile: "+err.Error()).Err
	}

	// 按全局用户权限与目标 Profile、全局覆盖、默认值的顺序查找这个动作的策略。
	operation := adapterops.ActionOperation(action.GetName())
	rule, err := c.toolRule(ctx, provider, operation)
	if err != nil {
		return pb.ToolPolicy_TOOL_POLICY_UNSPECIFIED, failure(pb.ErrorCode_ERROR_CODE_INTERNAL, "read adapter action policy: "+err.Error()).Err
	}
	parent, _ := router.ParentInvocation(in)
	if !sameOriginInstance(parent, target) || !adapterops.AllowsChatType(action, target) {
		return pb.ToolPolicy_TOOL_POLICY_DENY, nil
	}
	if !allowsActionUser(action, rule.Permissions, parent, target) {
		return pb.ToolPolicy_TOOL_POLICY_DENY, nil
	}
	policy, err := view.effective(provider, operation, true, defaultActionPolicy(action), func() (pb.ToolPolicy, error) {
		return rule.Policy, nil
	})
	if err != nil {
		return pb.ToolPolicy_TOOL_POLICY_UNSPECIFIED, failure(pb.ErrorCode_ERROR_CODE_INTERNAL, "read adapter action policy: "+err.Error()).Err
	}
	return policy, nil
}

// AuthorizeAdapterAction 检查 Agent 现在能否在 target 上执行 action。
// 如果需要确认，从 in 取得原始会话，把 arguments 中的原始 JSON 展示给用户。
// 用户拒绝、无法确认、确认期间权限被收回或调用结束时，返回错误。
// 返回 nil 只表示策略检查通过。调用方仍须检查目标权限和实例是否被替换，再提交动作。
func (c *Catalog) AuthorizeAdapterAction(ctx context.Context, caller router.Caller, in *wire.Inbound, target *pb.Target, action *pb.ActionDeclaration, arguments, model string) *pb.ErrorInfo {
	// 1. 读取目标的当前策略。若策略拒绝就返回，不能沿用查目录时的结果。
	policy, safe := c.adapterActionPolicy(ctx, caller, in, target, action)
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
		title := adapterops.ActionOperation(action.GetName()) + " [" + target.GetAdapterInstanceId()
		if sid := message.SessionFromProto(target); sid != "" {
			title = adapterops.ActionOperation(action.GetName()) + " [" + sid
		}
		title += "]"
		if c.confirmAction == nil {
			return failure(pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, "adapter action confirmation is unavailable").Err
		}
		_, safe := c.confirmAction(ctx, caller, parent, title, arguments, true, model)
		if safe != nil {
			return safe
		}

		// 3. 用户同意后重新读取同一动作的策略。等待期间如果改为拒绝，同意也不能放行。
		policy, safe = c.adapterActionPolicy(ctx, caller, in, target, action)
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
