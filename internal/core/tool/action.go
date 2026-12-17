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

// defaultAdapterActionPolicy 在没有 Profile 或全局覆盖时允许平台动作。
// Effect 只描述副作用，不改变这个默认值。
const defaultAdapterActionPolicy = pb.ToolPolicy_TOOL_POLICY_ALLOW

// SetAdapterDescriptors 在服务发布前绑定只读的 Adapter 声明查询。
// describe 接收已安装组件 ID；返回 nil 表示没有在线声明，不删除该组件已有的策略覆盖。
func (c *Catalog) SetAdapterDescriptors(describe func(string) *pb.AdapterDescriptor) {
	c.adapterDescriptors = describe
}

// mergeAdapterActions 将在线 Adapter 注册过的动作加入 entries，区分组件 ID 和动作版本。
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
			mergeOperation(entries, installed.PluginID, adapterops.ActionOperation(action.GetName(), action.GetVersion()), defaultAdapterActionPolicy, action.GetEffect())
		}
	}
	return nil
}

// AdapterActionPolicies 为 Agent 查询 target 的动作目录时读取 actions 的策略。
// 消息服务已经检查了 target，in 提供触发本次查询的原始调用。
// 如果调用方不是 Agent，或没有动作可查，返回 nil、nil。
// 返回的映射以动作声明指针为键，保留允许、确认和拒绝项。读取失败时不返回部分结果。
func (c *Catalog) AdapterActionPolicies(ctx context.Context, caller router.Caller, in *wire.Inbound, target *pb.Target, actions []*pb.ActionDeclaration) (map[*pb.ActionDeclaration]pb.ToolPolicy, *pb.ErrorInfo) {
	// 1. 核实请求来自当前连接的 Agent，找到保存这些动作策略的 Adapter 组件。
	if len(actions) == 0 {
		return nil, nil
	}
	provider, safe := c.adapterActionProvider(ctx, caller, target)
	if safe != nil || provider == "" {
		return nil, safe
	}

	// 2. 读取一次目标 Profile 和全局覆盖。同一份目录里的动作使用同一组设置。
	view, err := c.adapterActionView(ctx, in, target)
	if err != nil {
		return nil, failure(pb.ErrorCode_ERROR_CODE_INTERNAL, "read action profile: "+err.Error()).Err
	}
	global, err := c.overrides(ctx)
	if err != nil {
		return nil, failure(pb.ErrorCode_ERROR_CODE_INTERNAL, "read action policies: "+err.Error()).Err
	}

	// 3. 分别查找每个版本的策略。拒绝项也返回给目录服务，由它从结果中删掉。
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

// adapterActionProvider 找到 target 所属 Adapter 的安装 ID，供 Agent 读取动作策略。
// 调试和普通插件返回空 ID，不报错。旧 Agent 连接返回 CANCELLED。
// Adapter 已卸载时返回 UNAVAILABLE。
func (c *Catalog) adapterActionProvider(ctx context.Context, caller router.Caller, target *pb.Target) (string, *pb.ErrorInfo) {
	// 1. 从可信 Session 判定本次请求是否来自当前 Agent；普通插件不使用这套策略。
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

	// 2. 查可信安装记录找到策略归属；不由动作前缀或实例别名推导组件。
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
// name 是动作限定名，version 是已通过检查的请求版本。普通插件不读取 Agent 策略。
func (c *Catalog) adapterActionPolicy(ctx context.Context, caller router.Caller, in *wire.Inbound, target *pb.Target, name string, version uint32) (pb.ToolPolicy, *pb.ErrorInfo) {
	// 1. 识别策略归属；普通插件不经过 Agent 的 Profile 策略。
	provider, safe := c.adapterActionProvider(ctx, caller, target)
	if safe != nil || provider == "" {
		return defaultAdapterActionPolicy, safe
	}

	// 2. 读取实际目标的 Profile，不沿用发现时的策略快照。
	view, err := c.adapterActionView(ctx, in, target)
	if err != nil {
		return pb.ToolPolicy_TOOL_POLICY_UNSPECIFIED, failure(pb.ErrorCode_ERROR_CODE_INTERNAL, "read action profile: "+err.Error()).Err
	}

	// 3. 查询这个动作版本。先看目标 Profile，再看全局覆盖；都没设置就用默认值。
	operation := adapterops.ActionOperation(name, version)
	policy, err := view.effective(provider, operation, true, defaultAdapterActionPolicy, func() (pb.ToolPolicy, error) {
		return c.store.Policy.GetTool(ctx, provider, operation)
	})
	if err != nil {
		return pb.ToolPolicy_TOOL_POLICY_UNSPECIFIED, failure(pb.ErrorCode_ERROR_CODE_INTERNAL, "read adapter action policy: "+err.Error()).Err
	}
	return policy, nil
}

// AuthorizeAdapterAction 检查 Agent 现在能否在 target 上执行 name 指定的动作版本。
// 如果需要确认，从 in 取得原始会话，把 arguments 中的原始 JSON 展示给用户。
// 用户拒绝、无法确认、确认期间权限被收回或调用结束时，返回错误。
// 返回 nil 只表示策略检查通过。调用方仍须检查目标权限和实例是否被替换，再提交动作。
func (c *Catalog) AuthorizeAdapterAction(ctx context.Context, caller router.Caller, in *wire.Inbound, target *pb.Target, name string, version uint32, arguments string) *pb.ErrorInfo {
	// 1. 重新读取执行策略，不把发现时的可见性当成授权。
	policy, safe := c.adapterActionPolicy(ctx, caller, in, target, name, version)
	if safe != nil {
		return safe
	}

	// 2. 如果策略要求确认，向触发本次调用的用户发确认消息。
	// 消息显示本次实际选择的会话或实例，以及要发给平台的参数。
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

		// 用户点击只同意本次请求；等待期间新增的拒绝仍优先。
		policy, safe = c.adapterActionPolicy(ctx, caller, in, target, name, version)
		if safe != nil {
			return safe
		}
		if policy == pb.ToolPolicy_TOOL_POLICY_DENY {
			return failure(pb.ErrorCode_ERROR_CODE_PERMISSION_DENIED, "agent profile revoked this adapter action").Err
		}
	}

	// 3. 父调用结束时不能携带刚获得的确认继续执行。
	if ctx.Err() != nil {
		return contextFailure(ctx).Err
	}
	return nil
}
