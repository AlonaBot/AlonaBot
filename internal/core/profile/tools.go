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

// IsAdapterActionOperation 检查 operation 是否为带版本的动作键，以及动作名是否以 platform 加点号开头。
// 它不查在线实例，也不检查动作是否已经注册。
func IsAdapterActionOperation(platform, operation string) bool {
	name := adapterops.ActionOperationName(operation)
	return validate.IsAdapterEventType(name) && strings.HasPrefix(name, platform+".")
}

// Operation 标识某个组件下的一条策略。
// 如果是平台动作，PluginID 指 Adapter 的安装 ID，Name 包含动作的限定名和版本。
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
	// 1. 从当前 Profile 读取组件开关。默认 Profile 没有单独的工具覆盖，到这里就返回。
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

	// 2. 按组件 ID 和完整名称查找策略。工具和操作即使同名，也有各自的设置。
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

// PutTools 为 id 指定的非默认 Profile 保存 policies。
// inherit 删除对应条目的覆盖；请求没列出的条目不变。任一条目无效时都不写入。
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

// checkToolProvider 检查 row 是否属于一个已安装的组件。
// Adapter 离线也可配置，但只能配置本平台带版本的动作，不能配置成插件工具。
// 其他组件仍按插件和 Agent 的安装记录检查。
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
