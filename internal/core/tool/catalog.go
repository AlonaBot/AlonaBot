// Package tool 提供工具目录、调用策略及带父调用链的工具执行与用户确认。
//
// [Catalog] 合并在线及休眠路由、动态操作目录与状态库策略覆盖。
// 工具列表只返回调用方可访问且策略允许的工具；管理查询同时保留未声明工具的覆盖。
// [Catalog.RegisterInvoke] 装配 Broker 转发与 Core 直接发送的确认消息，确认随父调用失效。
//
// 包的组成：
//
//   - [Catalog.Policies] 汇总工具、托管操作与平台动作的管理目录。
//   - [Catalog.AdapterActionPolicies] 为 Agent 发现计算可见策略；
//     [Catalog.AuthorizeAdapterAction] 执行前复核策略，不等待平台请求或结果。
package tool

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/permission"
	"github.com/AlonaBot/AlonaBot/internal/core/profile"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
	"github.com/AlonaBot/AlonaBot/internal/core/state/database"
	"github.com/AlonaBot/AlonaBot/internal/core/state/policy"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
)

// schemaVersion 是 Core 工具接口的 Protobuf 载荷版本。
const schemaVersion = 1

// visibilityBudgetParts 是可见性查询超时计算使用的剩余期限除数。
const visibilityBudgetParts = 2

const (
	// ToolIdentity 标识工具策略目录中的独立工具。
	ToolIdentity = "tool"
	// OperationIdentity 标识工具策略目录中的托管操作。
	OperationIdentity = "operation"
)

// Catalog 将已安装组件声明的工具和动作，与数据库保存的策略整合成一份目录。
// 开始收请求前必须设置路由和确认回调。查询得到的策略只对当前查询有效。
type Catalog struct {
	store              *state.Store
	router             *router.Router
	agent              func(context.Context) (string, error) // 解析调用方条件中的 Agent 别名；返回空 ID 表示未安装。
	profiles           profile.Reader
	adapterDescriptors func(string) *pb.AdapterDescriptor                                                                           // 装配后只读；运行时返回已激活组件的声明。
	confirmAction      func(context.Context, router.Caller, *router.Invocation, string, string, bool, string) (bool, *pb.ErrorInfo) // 与普通工具共用确认按钮和父调用期限。
	invoker            *invoker
}

// ToolPolicyEntry 列出当前目录身份、缺省策略、已保存覆盖与用户权限。
type ToolPolicyEntry struct {
	PluginID, Service  string
	Description        string
	Identities         []string       // 按 tool、operation 排列；仅保存覆盖时为空数组。
	Default            pb.ToolPolicy  // UNSPECIFIED 表示目录没有可用的缺省策略。
	Override           pb.ToolPolicy  // UNSPECIFIED 表示没有已保存覆盖。
	Effect             pb.ToolEffect  // 副作用类别；平台动作据此决定缺省策略。
	Permissions        []string       // 管理员附加的全局用户权限；空表示不额外限制。
	DeclaredPermission *pb.Permission // 组件自身声明的纯用户权限；无声明时为 anyone。
}

// New 创建从 r 读取工具声明、从 store 读取策略、经 agent 解析 Agent 别名的目录。
func New(store *state.Store, r *router.Router, profiles profile.Reader, agent func(context.Context) (string, error)) *Catalog {
	return &Catalog{store: store, router: r, profiles: profiles, agent: agent}
}

// Register 将工具查询和操作目录同步注册到固定服务分流器。
func (c *Catalog) Register(m *router.Mux) {
	m.Handle(wire.ServiceToolList, c.list)
	m.Handle(wire.ServiceToolSyncOperations, c.syncOperations)
	m.Handle(wire.ServiceToolOperationPolicies, c.operationPolicies)
}

// Effective 优先返回持久化覆盖，否则读取已声明工具的缺省策略。
// 没有覆盖且缺少工具声明时返回 NOT_FOUND；激活与访问检查由调用方负责。
func (c *Catalog) Effective(ctx context.Context, pluginID, service string) (pb.ToolPolicy, error) {
	p, err := c.store.Policy.GetTool(ctx, pluginID, service)
	if !errors.Is(err, database.ErrNotFound) {
		return p, err
	}

	// 没有覆盖时才看声明；组件休眠时仍可从已提交的声明取得默认值。
	if route := toolRoute(c.router.PluginRoutes(pluginID), service); route != nil {
		return route.GetTool().GetDefaultPolicy(), nil
	}

	return pb.ToolPolicy_TOOL_POLICY_UNSPECIFIED, policyError(pb.ErrorCode_ERROR_CODE_NOT_FOUND, fmt.Sprintf("tool %s/%s not found", pluginID, service))
}

// accessible 目录查询时只判断调用方是否可能通过。
func (c *Catalog) accessible(ctx context.Context, route *pb.RouteDescriptor, callerID, providerID string, discover bool, parent *router.Invocation) (bool, error) {
	input := permission.Input{Caller: callerID, Provider: providerID, Agent: c.agent, Discover: discover}
	if parent != nil {
		input.Granted = parent.Event.GetActor().GetPermissions()
	}
	result, err := input.Evaluate(ctx, route.GetPermission())
	return result == permission.Allowed, err
}

// allowsUser 检查发起调用的用户是否满足管理员附加的工具用户权限；
// 未设限制时放行，设置了限制但缺少可信用户上下文时拒绝。
func allowsUser(extra []string, parent *router.Invocation) bool {
	if len(extra) == 0 {
		return true
	}
	if parent == nil || parent.Event.GetActor() == nil {
		return false
	}
	return permission.User(permission.Override(extra), parent.Event.GetActor().GetPermissions())
}

// toolRule 读取工具或操作的全局策略与用户权限覆盖；缺少记录时返回零值。
func (c *Catalog) toolRule(ctx context.Context, pluginID, service string) (policy.Tool, error) {
	row, err := c.store.Policy.GetToolRule(ctx, pluginID, service)
	if errors.Is(err, database.ErrNotFound) {
		return policy.Tool{}, nil
	}
	return row, err
}

// SetPolicy 原子保存一组 ALLOW、CONFIRM 或 DENY 覆盖；UNSPECIFIED 删除覆盖。
// 安装记录缺失返回 NOT_FOUND，未知策略返回 INVALID_ARGUMENT；成功返回前已提交事务。
func (c *Catalog) SetPolicy(ctx context.Context, rows ...policy.Tool) error {
	for index, row := range rows {
		switch row.Policy {
		case pb.ToolPolicy_TOOL_POLICY_UNSPECIFIED, pb.ToolPolicy_TOOL_POLICY_ALLOW, pb.ToolPolicy_TOOL_POLICY_CONFIRM, pb.ToolPolicy_TOOL_POLICY_DENY:
		default:
			return policyError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, fmt.Sprintf("items[%d]: unknown tool policy %d", index, row.Policy))
		}
	}
	err := c.store.SetToolPolicy(ctx, rows...)
	if errors.Is(err, database.ErrNotFound) {
		return policyError(pb.ErrorCode_ERROR_CODE_NOT_FOUND, err.Error())
	}
	return err
}

// Policies 返回管理界面的完整策略目录。它包括已声明的工具、当前操作、在线平台动作，以及已保存但没有声明的覆盖。
// 结果按组件 ID 和完整名称排序，不能用来判断动作是否有权执行。
func (c *Catalog) Policies(ctx context.Context) ([]ToolPolicyEntry, error) {
	// 1. 从数据库的覆盖项开始建目录，这样没启动或已撤下声明的条目也可以管理。
	entries, err := c.overrides(ctx)
	if err != nil {
		return nil, err
	}

	// 2. 把插件工具和当前代次的操作补进目录。若同名，保留不同身份，不覆盖管理员的设置。
	for pluginID, declaration := range c.router.PluginDeclarations() {
		for _, route := range declaration.Routes {
			if route.GetKind() != pb.RouteKind_ROUTE_KIND_TOOL {
				continue
			}

			spec := route.GetTool()
			key := pluginID + "/" + spec.GetName()
			entry := entries[key]
			entry.PluginID, entry.Service = pluginID, spec.GetName()
			entry.Identities = []string{ToolIdentity}
			entry.Description = spec.GetDescription()
			entry.Default, entry.Effect = spec.GetDefaultPolicy(), spec.GetEffect()
			entry.DeclaredPermission = permission.ExtractUser(route.GetPermission())
			entries[key] = entry
		}

		declared, observed := declaration.DeclaredOperations, declaration.ObservedOperations
		for name, effect := range observed {
			if declared[name] == nil {
				mergeOperation(entries, pluginID, name, "", pb.ToolPolicy_TOOL_POLICY_ALLOW, effect)
			}
		}
		for name, spec := range declared {
			effect := spec.GetEffect()
			if latest, ok := observed[name]; ok {
				effect = latest
			}

			mergeOperation(entries, pluginID, name, spec.GetDescription(), spec.GetDefaultPolicy(), effect)
		}
	}

	// 3. 补入在线 Adapter 的动作，同名的多个版本共用一行。
	if err := c.mergeAdapterActions(ctx, entries); err != nil {
		return nil, err
	}

	result := make([]ToolPolicyEntry, 0, len(entries))
	for _, entry := range entries {
		if entry.DeclaredPermission == nil {
			entry.DeclaredPermission = permission.ExtractUser(nil)
		}
		result = append(result, entry)
	}
	slices.SortFunc(result, func(a, b ToolPolicyEntry) int {
		return cmp.Compare(a.PluginID+"/"+a.Service, b.PluginID+"/"+b.Service)
	})
	return result, nil
}

// mergeOperation 补充操作身份，沿用同名工具缺省策略，重复操作取最严格的副作用类别。
func mergeOperation(entries map[string]ToolPolicyEntry, pluginID, name, description string, fallback pb.ToolPolicy, effect pb.ToolEffect) {
	key := pluginID + "/" + name
	entry := entries[key]
	entry.PluginID, entry.Service = pluginID, name
	if description != "" {
		entry.Description = description
	}
	if slices.Contains(entry.Identities, OperationIdentity) {
		effect = max(entry.Effect, effect)
	} else {
		entry.Identities = append(entry.Identities, OperationIdentity)
	}
	if entry.Default == pb.ToolPolicy_TOOL_POLICY_UNSPECIFIED {
		entry.Default = fallback
	}

	entry.Effect = effect
	entries[key] = entry
}

// overrides 按完整名字索引持久化覆盖，无覆盖时返回空映射。
func (c *Catalog) overrides(ctx context.Context) (map[string]ToolPolicyEntry, error) {
	rows, err := c.store.Policy.Tools(ctx)
	if err != nil {
		return nil, err
	}
	entries := make(map[string]ToolPolicyEntry, len(rows))
	for _, row := range rows {
		entries[row.PluginID+"/"+row.Service] = ToolPolicyEntry{
			PluginID:    row.PluginID,
			Service:     row.Service,
			Identities:  []string{},
			Override:    row.Policy,
			Permissions: row.Permissions,
		}
	}
	return entries, nil
}

// list 返回在线及可唤醒插件中策略允许调用方使用的工具，按完整名字排序。
func (c *Catalog) list(ctx context.Context, caller router.Caller, in *wire.Inbound) wire.Response {
	// 1. 建立本次查询使用的策略视图。正在检查可见性的工具不能再查目录，以免递归调用。
	if err := decodeCatalogRequest(in, &pb.ToolListRequest{}); err != nil {
		return wire.Response{Err: err}
	}

	parent, _ := router.ParentInvocation(in)
	if parent != nil && parent.CheckingToolVisibility {
		return failure(pb.ErrorCode_ERROR_CODE_CALL_CYCLE, "tool visibility cannot query the tool list")
	}
	view, err := c.resolveProfilePolicy(ctx, in)
	if err != nil {
		return failure(pb.ErrorCode_ERROR_CODE_INTERNAL, "read profile policies: "+err.Error())
	}
	global := sync.OnceValues(func() (map[string]ToolPolicyEntry, error) { return c.overrides(ctx) })

	// 2. 从在线或可唤醒的工具里排除调用方无权使用的项。条件工具留到下一步判断。
	result := &pb.ToolListResponse{}
	batches := make(map[string][]visibilityCandidate)
	for pluginID, routes := range c.router.CallableRoutes(pb.RouteKind_ROUTE_KIND_TOOL) {
		for _, route := range routes {
			spec := route.GetTool()
			allowed, err := c.accessible(ctx, route, caller.PluginID, pluginID, true, nil)
			if err != nil {
				return failure(pb.ErrorCode_ERROR_CODE_INTERNAL, "resolve tool access: "+err.Error())
			}
			if !allowed {
				continue
			}
			name := pluginID + "/" + spec.GetName()
			globalEntries, err := global()
			if err != nil {
				return failure(pb.ErrorCode_ERROR_CODE_INTERNAL, "read tool policy: "+err.Error())
			}
			globalEntry := globalEntries[name]
			if !allowsUser(globalEntry.Permissions, parent) {
				continue
			}
			p, err := view.effective(pluginID, spec.GetName(), false, spec.GetDefaultPolicy(), func() (pb.ToolPolicy, error) {
				return globalEntry.Override, nil
			})
			if err != nil {
				return failure(pb.ErrorCode_ERROR_CODE_INTERNAL, "read tool policy: "+err.Error())
			}
			if p == pb.ToolPolicy_TOOL_POLICY_DENY {
				continue
			}
			entry := &pb.ToolInfo{Name: name, Description: spec.GetDescription(), InputSchemaJson: spec.GetInputSchemaJson(), Policy: p, Effect: spec.GetEffect()}
			result.Tools = append(result.Tools, entry)
			switch spec.GetVisibility() {
			case pb.ToolVisibility_TOOL_VISIBILITY_ALWAYS:
				entry.AlwaysVisible = true
			case pb.ToolVisibility_TOOL_VISIBILITY_CONDITIONAL:
				if parent != nil {
					batches[pluginID] = append(batches[pluginID], visibilityCandidate{route.GetRouteId(), entry})
				}
			}
		}
	}

	// 3. 在剩余期限内按组件查询条件工具。某个组件查询失败时，延后显示它的工具，不丢弃整个目录。
	if len(batches) > 0 {
		if deadline, ok := ctx.Deadline(); ok {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, time.Until(deadline)/visibilityBudgetParts)
			defer cancel()
		}
		var queries sync.WaitGroup
		for pluginID, batch := range batches {
			queries.Go(func() {
				if err := c.resolveVisibility(ctx, parent, pluginID, batch); err != nil {
					slog.Warn(fmt.Sprintf("Core deferred conditional tools from component %s because the visibility query failed: %v", pluginID, err))
				}
			})
		}
		queries.Wait()
	}

	slices.SortFunc(result.Tools, func(a, b *pb.ToolInfo) int { return cmp.Compare(a.GetName(), b.GetName()) })
	return toolResponse(result)
}

// failure 构造不带业务载荷的工具错误响应。
func failure(code pb.ErrorCode, message string) wire.Response {
	return wire.Response{Err: &pb.ErrorInfo{Code: code, SafeMessage: message}}
}

// policyError 构造带公开错误码的策略错误。
func policyError(code pb.ErrorCode, message string) error {
	return &wire.CallError{ErrorInfo: &pb.ErrorInfo{Code: code, SafeMessage: message}}
}
