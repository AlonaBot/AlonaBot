package profile

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/AlonaBot/AlonaBot/contracts/adapterops"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/core/state/profile"
)

// IsAdapterActionOperation 核对 operation 是 platform 命名空间下的规范动作键，并含有效版本。
// 这里只校验身份格式，不要求实例在线，也不证明该版本已登记或可以执行。
func IsAdapterActionOperation(platform, operation string) bool {
	name := adapterops.ActionOperationName(operation)
	return validate.IsAdapterEventType(name) && strings.HasPrefix(name, platform+".")
}

// Operation 用组件 ID 和原始操作名标识持久化覆盖。
// 平台动作由 Adapter 组件持有，Name 包含限定动作名与版本。
type Operation struct {
	PluginID string `json:"plugin_id"`
	Name     string `json:"name"`
}

// ToolPolicy 指定工具或确认操作的策略；输入 inherit 删除这项覆盖。
// Tool 和 Operation 二选一；Tool 使用「组件 ID/工具名」。
type ToolPolicy struct {
	Tool      string     `json:"tool,omitempty"`
	Operation *Operation `json:"operation,omitempty"`
	Policy    string     `json:"policy"`
}

// ToolPolicies 编码工具策略集合供管理端读取。
type ToolPolicies struct {
	Items []ToolPolicy `json:"items"` // 写入时必须提供数组；空数组不修改任何项。
}

// ToolPolicy 从本次快照读取工具或确认操作的覆盖及所属插件开关。
// 缺少覆盖返回 UNSPECIFIED，缺少开关表示启用。
func (s *Service) ToolPolicy(id, pluginID, name string, operation bool) (policy pb.ToolPolicy, enabled bool, err error) {
	// 1. 从同一快照读组件开关；默认 Profile 保留开关，但没有独立的工具策略覆盖。
	if _, err := s.find(id); err != nil {
		return pb.ToolPolicy_TOOL_POLICY_UNSPECIFIED, false, err
	}
	enabled = true
	for _, row := range s.snapshot.Plugins {
		if row.ProfileID == id && row.PluginID == pluginID {
			enabled = row.Enabled
			break
		}
	}
	if id == Default {
		return policy, enabled, nil
	}

	// 2. 以组件、完整名字和工具或操作身份查找覆盖，不让同名项碰撞。
	for _, row := range s.snapshot.Tools {
		if row.ProfileID != id || row.PluginID != pluginID || row.Name != name || row.Operation != operation {
			continue
		}
		switch row.Policy {
		case "allow":
			return pb.ToolPolicy_TOOL_POLICY_ALLOW, enabled, nil
		case "confirm":
			return pb.ToolPolicy_TOOL_POLICY_CONFIRM, enabled, nil
		case "deny":
			return pb.ToolPolicy_TOOL_POLICY_DENY, enabled, nil
		default:
			return policy, enabled, invalid("invalid stored tool policy: " + row.Policy)
		}
	}
	return policy, enabled, nil
}

// Tools 列出该配置文件已保存的策略覆盖。
func (s *Service) Tools(id string) (ToolPolicies, error) {
	if _, err := s.find(id); err != nil {
		return ToolPolicies{}, err
	}
	result := ToolPolicies{Items: []ToolPolicy{}}
	for _, row := range s.snapshot.Tools {
		if row.ProfileID == id {
			item := ToolPolicy{Policy: row.Policy}
			if row.Operation {
				item.Operation = &Operation{row.PluginID, row.Name}
			} else {
				item.Tool = row.PluginID + "/" + row.Name
			}
			result.Items = append(result.Items, item)
		}
	}
	slices.SortFunc(result.Items, func(a, b ToolPolicy) int { return cmp.Compare(toolKey(a), toolKey(b)) })
	return result, nil
}

// toolKey 为工具策略构造区分工具与操作的键。
func toolKey(item ToolPolicy) string {
	if item.Operation != nil {
		return item.Operation.PluginID + "/" + item.Operation.Name + "/operation"
	}
	return item.Tool + "/tool"
}

// PutTools 为 id 指定的非默认 Profile 原子更新 policies 中的工具和操作覆盖。
// inherit 删除对应覆盖，未列出的键保持不变；任一条目校验失败时不提交。
func (s *Service) PutTools(ctx context.Context, id string, policies ToolPolicies) error {
	if _, err := s.find(id); err != nil {
		return err
	}
	if id == Default {
		return invalid("default profile tool policies use the global tool policy endpoint")
	}
	if policies.Items == nil {
		return invalid("items array is required")
	}

	// 1. 先校验全部策略、身份与安装记录。
	rows := make([]profile.Tool, 0, len(policies.Items))
	for _, item := range policies.Items {
		switch item.Policy {
		case "allow", "confirm", "deny", "inherit":
		default:
			return invalid("invalid tool policy")
		}
		row := profile.Tool{ProfileID: id, Policy: item.Policy}
		if (item.Tool == "") == (item.Operation == nil) {
			return invalid("exactly one tool or operation is required")
		}
		if item.Operation != nil {
			row.PluginID, row.Name, row.Operation = item.Operation.PluginID, item.Operation.Name, true
			if row.Name == "" {
				return invalid("operation name is required")
			}
		} else {
			var found bool
			row.PluginID, row.Name, found = strings.Cut(item.Tool, "/")
			if !found || !validate.IsServiceName(row.Name) {
				return invalid("invalid tool name")
			}
		}
		if err := s.checkToolProvider(row); err != nil {
			return err
		}
		rows = append(rows, row)
	}

	// 2. 按工具或操作身份原子更新配置文件。
	if err := s.opt.Store.Profile.PutTools(ctx, rows); err != nil {
		return err
	}

	// 3. 持久化后刷新运行时快照；刷新失败不撤回已提交的策略。
	return s.refreshAfterCommit(ctx)
}

// checkToolProvider 核对 row 的组件归属与操作身份。
// 已安装的 Adapter 可离线配置本平台的版本化动作，不接受工具身份或其他平台的动作键。
// 非 Adapter 的条目仍使用既有插件与 Agent 安装校验。
func (s *Service) checkToolProvider(row profile.Tool) error {
	for _, installed := range s.installs {
		if installed.PluginID != row.PluginID || installed.Uninstalled || installed.Role != component.RoleAdapter {
			continue
		}
		if row.Operation && IsAdapterActionOperation(installed.AdapterID, row.Name) {
			return nil
		}
		return invalid("adapter tool policy requires a versioned action operation in its namespace")
	}
	_, err := s.plugin(row.PluginID)
	return err
}
