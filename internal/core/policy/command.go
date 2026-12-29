package policy

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/permission"
	"github.com/AlonaBot/AlonaBot/internal/core/state/policy"
)

// ScopeLevel 区分命令策略的覆盖层级。
type ScopeLevel int

const (
	// ScopePlugin 覆盖插件的全部命令。
	ScopePlugin ScopeLevel = iota
	// ScopeGroup 覆盖规范命令路径下的组。
	ScopeGroup
	// ScopeRoute 覆盖稳定路由 ID 对应的命令。
	ScopeRoute
)

const (
	pluginScopeKey   = "plugin"
	groupScopePrefix = "group:"
	routeScopePrefix = "route:"
)

// Scope 定位插件、命令组或路由；无关层级的字段不参与定位。
type Scope struct {
	Kind    ScopeLevel
	Group   []string // ScopeGroup 使用规范命令路径的前缀 token
	RouteID string   // ScopeRoute 使用稳定路由 ID
}

// Override 保存显式覆盖，nil 表示继承上层。
type Override struct {
	Permissions []string // 非 nil 的空集合表示不要求权限
	Enabled     *bool
}

// ScopedOverride 将覆盖绑定到所属作用域。
type ScopedOverride struct {
	Scope    Scope
	Override Override
}

// PluginOverride 标识批量更新中的单条组件命令覆盖。
type PluginOverride struct {
	PluginID string
	Scope    Scope
	Override Override
}

// SetOverride 保存权限与启用覆盖，成功返回前已完成持久化；两项都为 nil 时恢复继承。
// 重复或非法权限名返回 INVALID_ARGUMENT；有效列表按字典序保存。
func (p *Policy) SetOverride(ctx context.Context, pluginID string, s Scope, o Override) error {
	return p.SetOverrides(ctx, []PluginOverride{{PluginID: pluginID, Scope: s, Override: o}})
}

// SetOverrides 原子校验并保存多条跨组件命令覆盖；全部提交后只触发一次变更通知。
func (p *Policy) SetOverrides(ctx context.Context, items []PluginOverride) error {
	rows := make([]policy.Command, 0, len(items))
	for index, item := range items {
		if err := checkScope(item.Scope); err != nil {
			if len(items) > 1 {
				return invalidArgument(fmt.Sprintf("items[%d]: %v", index, err))
			}
			return err
		}
		permissions := slices.Clone(item.Override.Permissions)
		slices.Sort(permissions)
		for i, name := range permissions {
			if !validate.IsPermissionName(name) {
				msg := "invalid permission name: " + name
				if len(items) > 1 {
					msg = fmt.Sprintf("items[%d]: %s", index, msg)
				}
				return invalidArgument(msg)
			}
			if i > 0 && permissions[i-1] == name {
				msg := "duplicate permission name: " + name
				if len(items) > 1 {
					msg = fmt.Sprintf("items[%d]: %s", index, msg)
				}
				return invalidArgument(msg)
			}
		}
		rows = append(rows, policy.Command{
			PluginID:    item.PluginID,
			Scope:       scopeKey(item.Scope),
			Permissions: permissions,
			Enabled:     item.Override.Enabled,
		})
	}

	if err := p.store.Policy.PutCommands(ctx, rows); err != nil {
		return err
	}
	if len(rows) > 0 && p.commandsChanged != nil {
		p.commandsChanged()
	}
	return nil
}

// CommandOverrides 是单个组件命令覆盖的一次性快照，读取后不再访问数据库。
type CommandOverrides struct{ rows []policy.Command }

// CommandOverrides 读取一个组件的命令覆盖。
func (p *Policy) CommandOverrides(ctx context.Context, pluginID string) (CommandOverrides, error) {
	rows, err := p.store.Policy.Commands(ctx, pluginID)
	return CommandOverrides{rows}, err
}

// AllCommandOverrides 用一次查询读取全部组件的命令覆盖，没有覆盖的组件不在结果中。
func (p *Policy) AllCommandOverrides(ctx context.Context) (map[string]CommandOverrides, error) {
	rows, err := p.store.Policy.AllCommands(ctx)
	if err != nil {
		return nil, err
	}
	overrides := make(map[string]CommandOverrides)
	for _, row := range rows {
		overrides[row.PluginID] = CommandOverrides{append(overrides[row.PluginID].rows, row)}
	}
	return overrides, nil
}

// InstalledCommandOverrides 先读取全量命令覆盖，再按当前未卸载组件过滤，避免卸载清理后仍返回空组件。
func (p *Policy) InstalledCommandOverrides(ctx context.Context) ([]string, map[string]CommandOverrides, error) {
	overrides, err := p.AllCommandOverrides(ctx)
	if err != nil {
		return nil, nil, err
	}
	installs, err := p.store.Component.Installs(ctx)
	if err != nil {
		return nil, nil, err
	}
	pluginIDs := make([]string, 0, len(installs))
	for _, in := range installs {
		if !in.Uninstalled {
			pluginIDs = append(pluginIDs, in.PluginID)
		}
	}
	return pluginIDs, overrides, nil
}

// List 按作用域层级排序返回显式覆盖，作用域损坏时返回错误与已解析的条目。
func (o CommandOverrides) List() ([]ScopedOverride, error) {
	var overrides []ScopedOverride
	for _, row := range o.rows {
		s, err := storedScope(row.Scope)
		if err != nil {
			return overrides, err
		}
		overrides = append(overrides, ScopedOverride{Scope: s, Override: Override{Permissions: row.Permissions, Enabled: row.Enabled}})
	}
	slices.SortFunc(overrides, func(a, b ScopedOverride) int {
		if order := cmp.Compare(a.Scope.Kind, b.Scope.Kind); order != 0 {
			return order
		}
		if a.Scope.Kind == ScopeGroup {
			return slices.Compare(a.Scope.Group, b.Scope.Group)
		}
		return cmp.Compare(a.Scope.RouteID, b.Scope.RouteID)
	})
	return overrides, nil
}

// checkScope 校验插件、命令组或路由覆盖所需的字段。
func checkScope(s Scope) error {
	switch s.Kind {
	case ScopePlugin:
	case ScopeGroup:
		if len(s.Group) == 0 {
			return invalidArgument("command group is required")
		}
		for _, token := range s.Group {
			if !validate.IsCommandToken(token) {
				return invalidArgument("invalid command group token: " + token)
			}
		}
	case ScopeRoute:
		if s.RouteID == "" {
			return invalidArgument("route ID is required")
		}
	default:
		return invalidArgument("unknown scope kind")
	}
	return nil
}

// scopeKey 将命令覆盖作用域编码为状态库键。
func scopeKey(s Scope) string {
	switch s.Kind {
	case ScopePlugin:
		return pluginScopeKey
	case ScopeGroup:
		// 合法 token 不含空白，空格分隔可保留原始字节与 token 边界。
		return groupScopePrefix + strings.Join(s.Group, " ")
	default:
		return routeScopePrefix + s.RouteID
	}
}

// storedScope 将状态库键还原为命令覆盖作用域，拒绝未知前缀。
func storedScope(key string) (Scope, error) {
	switch {
	case key == pluginScopeKey:
		return Scope{Kind: ScopePlugin}, nil
	case strings.HasPrefix(key, groupScopePrefix):
		return Scope{Kind: ScopeGroup, Group: strings.Split(strings.TrimPrefix(key, groupScopePrefix), " ")}, nil
	case strings.HasPrefix(key, routeScopePrefix):
		return Scope{Kind: ScopeRoute, RouteID: strings.TrimPrefix(key, routeScopePrefix)}, nil
	default:
		return Scope{}, fmt.Errorf("unknown stored command scope %q", key)
	}
}

// CheckCommand 核对全局禁止、会话访问与路由权限；命令额外应用各层策略覆盖。
// 每次检查读取同一状态库快照；返回 nil 放行，读取失败返回 INTERNAL。
func (p *Policy) CheckCommand(ctx context.Context, pluginID string, route *pb.RouteDescriptor, actor *pb.Actor, target *pb.Target) *pb.ErrorInfo {
	// 1. 全局禁止优先，管理员身份与空权限集合都不能绕过。
	var subjects []policy.GlobalDeny
	if actor != nil {
		subjects = append(subjects, policy.GlobalDeny{Kind: string(DenyUser), AdapterID: target.GetAdapterId(), SubjectID: actor.GetExternalUserId()})
	}
	if target != nil {
		subjects = append(subjects, policy.GlobalDeny{Kind: string(DenyChat), AdapterID: target.GetAdapterId(), SubjectID: target.GetChatId()})
	}
	rows, denied, err := p.store.Policy.CommandSnapshot(ctx, pluginID, subjects)
	if err != nil {
		return &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_INTERNAL, SafeMessage: "read command policy: " + err.Error()}
	}
	if denied {
		return &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_PERMISSION_DENIED, SafeMessage: "command is globally denied"}
	}
	if failure := p.CheckSessionAccess(ctx, target); failure != nil {
		return failure
	}

	// 2. 与菜单共用同一份继承计算，命令派发保留全局禁止快照。
	enabled, permissions := commandState(rows, route)
	if !enabled {
		return &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, SafeMessage: "command is disabled"}
	}

	// 3. 按生效条件检查可信用户权限。
	if route.GetEvent().GetAccount() || permission.User(permissions, actor.GetPermissions()) {
		return nil
	}
	return &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_PERMISSION_DENIED, SafeMessage: "command permission is required"}
}

// SetCommandsChanged 在开始处理命令策略前装配持久化成功后的变化通知。
func (p *Policy) SetCommandsChanged(fn func()) { p.commandsChanged = fn }

// CommandState 返回逐层启用状态与最近显式权限，读取失败保留原错误。
func (p *Policy) CommandState(ctx context.Context, pluginID string, route *pb.RouteDescriptor) (enabled bool, permissions *pb.Permission, err error) {
	rows, _, err := p.store.Policy.CommandSnapshot(ctx, pluginID, nil)
	if err != nil {
		return false, nil, err
	}
	enabled, permissions = commandState(rows, route)
	return enabled, permissions, nil
}

// State 返回命令的逐层启用状态与最近显式权限。
func (o CommandOverrides) State(route *pb.RouteDescriptor) (enabled bool, permissions *pb.Permission) {
	return commandState(o.rows, route)
}

// commandState 按插件、命令组和路由的顺序计算命令启用状态与权限覆盖。
func commandState(rows []policy.Command, route *pb.RouteDescriptor) (bool, *pb.Permission) {
	if route.GetKind() != pb.RouteKind_ROUTE_KIND_COMMAND {
		return route.GetDefaultEnabled(), route.GetPermission()
	}

	overrides := make(map[string]policy.Command, len(rows))
	for _, row := range rows {
		overrides[row.Scope] = row
	}
	keys := []string{pluginScopeKey}
	if command := route.GetCommand(); command.GetMatch() == pb.CommandMatch_COMMAND_MATCH_PATH {
		path := command.GetPath()
		for length := 1; length < len(path); length++ {
			keys = append(keys, scopeKey(Scope{Kind: ScopeGroup, Group: path[:length]}))
		}
	}
	routeKey := scopeKey(Scope{Kind: ScopeRoute, RouteID: route.GetRouteId()})
	keys = append(keys, routeKey)
	permissions := route.GetPermission()
	enabled := true
	for _, key := range keys {
		override := overrides[key]
		if override.Enabled != nil && !*override.Enabled {
			enabled = false
		}
		if override.Permissions != nil {
			permissions = permission.Override(override.Permissions)
		}
	}
	if overrides[routeKey].Enabled == nil && !route.GetDefaultEnabled() {
		enabled = false
	}

	return enabled, permissions
}
