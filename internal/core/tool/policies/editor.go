// Package policies 校验工具授权并在同一事务中提交整批覆盖。
package policies

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/component/catalog"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
	"github.com/AlonaBot/AlonaBot/internal/core/profile"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/core/state/database"
	"github.com/AlonaBot/AlonaBot/internal/core/state/policy"
	"github.com/AlonaBot/AlonaBot/internal/core/tool"
	"github.com/AlonaBot/AlonaBot/internal/shared/concurrent"
)

// Editor 与安装流程共用目录锁和组件锁，防止校验后组件身份变化。
type Editor struct {
	Catalog     *catalog.Reader
	CatalogLock *sync.Mutex
	Locks       *concurrent.KeyedLock[string]
	Store       *state.Store
	Tools       *tool.Catalog
}

// optionalPermissions 区分 JSON 中省略 permissions 与显式传入 null 或数组。
type optionalPermissions struct {
	set   bool
	value []string
}

// UnmarshalJSON 在请求出现 permissions 字段时记录覆盖意图；null 与空数组都表示清除额外限制。
func (o *optionalPermissions) UnmarshalJSON(data []byte) error {
	o.set = true
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		o.value = nil
		return nil
	}
	var names []string
	if err := json.Unmarshal(data, &names); err != nil {
		return err
	}
	o.value = names
	return nil
}

// Update 按组件 ID 和服务名修改全局策略或用户权限；省略的字段保留现有值。
type Update struct {
	PluginID    string              `json:"plugin_id"`
	Service     string              `json:"service"` // 平台动作使用 adapter.action/<限定名>。
	Policy      *string             `json:"policy"`
	Permissions optionalPermissions `json:"permissions"`
}

// Put 按安装替换的锁顺序校验并提交策略；批量请求保留条目索引与错误码映射。
func (s *Editor) Put(ctx context.Context, items []Update, batch bool) error {
	// 1. 锁住本次修改涉及的安装记录，避免校验通过后、提交前组件身份发生变化。
	// 批量请求遵循目录锁在前、组件锁按 ID 排序的顺序。
	if batch {
		s.CatalogLock.Lock()
		defer s.CatalogLock.Unlock()
	}
	ids := make([]string, 0, len(items))
	for _, item := range items {
		ids = append(ids, item.PluginID)
	}
	slices.Sort(ids)
	for _, id := range slices.Compact(ids) {
		unlock := s.Locks.Lock(id)
		defer unlock()
	}

	// 2. 为整批策略核对安装归属、策略值与用户权限，保留未提交字段的现有值。有无效条目时只返回错误，不写库。
	pending := make(map[string]policy.Tool, len(items))
	rows := make([]policy.Tool, 0, len(items))
	for index, item := range items {
		key := item.PluginID + "/" + item.Service
		base, exists := pending[key]
		if !exists {
			existing, err := s.Store.Policy.GetToolRule(ctx, item.PluginID, item.Service)
			if err != nil && !errors.Is(err, database.ErrNotFound) {
				return err
			}
			base = policy.Tool{PluginID: item.PluginID, Service: item.Service, Policy: existing.Policy, Permissions: existing.Permissions}
		}
		row, err := s.checkToolPolicy(ctx, item, base)
		if err != nil {
			if !batch {
				return err
			}

			var detail *validate.Error
			errors.As(problem.Failure(err), &detail)
			code := detail.Code
			if code == pb.ErrorCode_ERROR_CODE_NOT_FOUND || code == pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION {
				code = pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT
			}
			return &validate.Error{Code: code, Message: fmt.Sprintf("items[%d]: %s", index, detail.Message)}
		}

		pending[key] = row
		rows = append(rows, row)
	}

	// 3. 所有条目通过后在同一次事务写入，管理员不会只保存成功的几项。
	return s.Tools.SetPolicy(ctx, rows...)
}

// checkToolPolicy 检查 item 是否属于已安装组件，并在 base 上合并更新字段。
// 即使 Adapter 离线，也能为它的动作设置策略或用户权限。
// 设置策略不会注册动作，也不会触发执行。
func (s *Editor) checkToolPolicy(ctx context.Context, item Update, base policy.Tool) (policy.Tool, error) {
	// 按安装记录判断组件角色。请求中的动作键不能替组件声明身份。
	row := base
	row.PluginID, row.Service = item.PluginID, item.Service
	installed, err := s.Catalog.Installed(ctx, item.PluginID)
	if err != nil {
		return row, err
	}
	if installed.Role == component.RoleAdapter {
		if !profile.IsAdapterActionOperation(installed.AdapterID, item.Service) {
			return row, problem.Invalid("adapter tool policy requires an action operation in its namespace")
		}
	} else if !validate.IsServiceName(item.Service) {
		// 操作名独立于 Service 语法，只接纳目录已记录的完整名字。
		entries, err := s.Tools.Policies(ctx)
		if err != nil {
			return row, err
		}
		if item.Service == "" || !slices.ContainsFunc(entries, func(entry tool.ToolPolicyEntry) bool {
			return entry.PluginID == item.PluginID && entry.Service == item.Service
		}) {
			return row, problem.Invalid("invalid tool service or unknown operation name")
		}
	}

	if item.Policy == nil && !item.Permissions.set {
		return row, problem.Invalid("policy or permissions is required")
	}

	// inherit 只移除全局覆盖，不修改已注册的动作或默认策略。
	if item.Policy != nil {
		switch *item.Policy {
		case "inherit":
			row.Policy = pb.ToolPolicy_TOOL_POLICY_UNSPECIFIED
		case "allow":
			row.Policy = pb.ToolPolicy_TOOL_POLICY_ALLOW
		case "confirm":
			row.Policy = pb.ToolPolicy_TOOL_POLICY_CONFIRM
		case "deny":
			row.Policy = pb.ToolPolicy_TOOL_POLICY_DENY
		default:
			return row, problem.Invalid("unknown tool policy")
		}
	}

	if item.Permissions.set {
		permissions := slices.Clone(item.Permissions.value)
		slices.Sort(permissions)
		for i, name := range permissions {
			if !validate.IsPermissionName(name) {
				return row, problem.Invalid("invalid permission name: " + name)
			}
			if i > 0 && permissions[i-1] == name {
				return row, problem.Invalid("duplicate permission name: " + name)
			}
		}
		if len(permissions) == 0 {
			permissions = nil
		}
		row.Permissions = permissions
	}
	return row, nil
}
