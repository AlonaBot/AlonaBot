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

// defaultAdapterActionPolicy 是平台动作没有显式策略时的缺省值；Effect 不参与权限决定。
const defaultAdapterActionPolicy = pb.ToolPolicy_TOOL_POLICY_ALLOW

// SetAdapterDescriptors 在服务发布前绑定只读的 Adapter 声明查询。
// describe 接收已安装组件 ID；返回 nil 表示没有在线声明，不删除该组件已有的策略覆盖。
func (c *Catalog) SetAdapterDescriptors(describe func(string) *pb.AdapterDescriptor) {
	c.adapterDescriptors = describe
}

// mergeAdapterActions 将条目按已安装 Adapter 的组件 ID 与动作版本合入 entries。
// 目录来自在线冻结声明，不调用平台，也不要求 Agent 已启动；查不到声明的历史覆盖保持原样。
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

// AdapterActionPolicies 为当前 Agent 的一次实例发现解析 actions 的策略。
// target 由消息服务准入，in 提供可信父调用；普通组件或空动作列表返回 nil、nil，不应用 Agent 策略。
// 成功的映射以动作声明指针为键，含拒绝和确认项；读取失败时返回安全错误，不返回部分目录。
// 发现只决定当前可见性，不授权之后的执行。
func (c *Catalog) AdapterActionPolicies(ctx context.Context, caller router.Caller, in *wire.Inbound, target *pb.Target, actions []*pb.ActionDeclaration) (map[*pb.ActionDeclaration]pb.ToolPolicy, *pb.ErrorInfo) {
	// 1. 仅在实际调用者是当前 Agent 且仍持有活动 Session 时定位策略归属。
	if len(actions) == 0 {
		return nil, nil
	}
	provider, safe := c.adapterActionProvider(ctx, caller, target)
	if safe != nil || provider == "" {
		return nil, safe
	}

	// 2. 两份策略视图各读取一次，避免每个动作重复访问状态库或看到不同批次的覆盖。
	view, err := c.adapterActionView(ctx, in, target)
	if err != nil {
		return nil, failure(pb.ErrorCode_ERROR_CODE_INTERNAL, "read action profile: "+err.Error()).Err
	}
	global, err := c.overrides(ctx)
	if err != nil {
		return nil, failure(pb.ErrorCode_ERROR_CODE_INTERNAL, "read action policies: "+err.Error()).Err
	}

	// 3. 每个版本只匹配自身操作键；拒绝项交给发现服务过滤。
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

// adapterActionProvider 为当前认证的 Agent Session 查找 target 所属 Adapter 的安装 ID。
// 调试与普通插件返回空 ID 且无错误；旧 Agent Session 返回 CANCELLED，提供方已卸载时返回 UNAVAILABLE。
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

// adapterActionView 读取实际目标的 Profile 策略快照。
// 与父调用同目标时使用框架已经绑定的 Profile；显式换目标时重新解析，避免沿用原会话覆盖。
func (c *Catalog) adapterActionView(ctx context.Context, in *wire.Inbound, target *pb.Target) (policySnapshot, error) {
	parent, _ := router.ParentInvocation(in)
	if parent != nil && sameActionProfileTarget(target, parent.DefaultTarget) {
		return c.profileSnapshot(ctx, in)
	}
	profiles, id, err := c.profiles.ToolProfile(ctx, target)
	return policySnapshot{profiles: profiles, id: id}, err
}

// sameActionProfileTarget 报告 target 能否沿用父调用的 Profile。
// 账号目标比较实例；会话目标比较完整 SID，以区分同一实例的群聊、私聊和话题。
func sameActionProfileTarget(target, parent *pb.Target) bool {
	if target.GetAdapterInstanceId() != parent.GetAdapterInstanceId() {
		return false
	}
	return target.GetChatId() == "" || message.SessionFromProto(target) == message.SessionFromProto(parent)
}

// adapterActionPolicy 按当前 Profile、全局覆盖与声明缺省值解析执行策略。
// name 使用限定名，version 必须与已经校验的动作版本一致；普通调用者不读取该 Agent 的策略。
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

	// 3. 用完整版本键合并 Profile、全局覆盖和缺省策略。
	operation := adapterops.ActionOperation(name, version)
	policy, err := view.effective(provider, operation, true, defaultAdapterActionPolicy, func() (pb.ToolPolicy, error) {
		return c.store.Policy.GetTool(ctx, provider, operation)
	})
	if err != nil {
		return pb.ToolPolicy_TOOL_POLICY_UNSPECIFIED, failure(pb.ErrorCode_ERROR_CODE_INTERNAL, "read adapter action policy: "+err.Error()).Err
	}
	return policy, nil
}

// AuthorizeAdapterAction 检查 Agent 对已准入 target 执行 name 指定版本的当前策略，不调用平台。
// in 提供可信父调用与真实交互身份；arguments 是待发给平台的原始 JSON，不由确认流程改写。
// 拒绝、无人确认、等待中撤权或上下文结束都返回安全错误。nil 仅表示本次策略检查通过，
// 调用方仍负责保持目标准入并复核实例代次后再提交动作。
func (c *Catalog) AuthorizeAdapterAction(ctx context.Context, caller router.Caller, in *wire.Inbound, target *pb.Target, name string, version uint32, arguments string) *pb.ErrorInfo {
	// 1. 重新读取执行策略，不把发现时的可见性当成授权。
	policy, safe := c.adapterActionPolicy(ctx, caller, in, target, name, version)
	if safe != nil {
		return safe
	}

	// 2. 确认发给原会话的可信用户，但展示将要实际执行的目标和参数。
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
