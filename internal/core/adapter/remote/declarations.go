package remote

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/adapter"
	"github.com/google/jsonschema-go/jsonschema"
)

type actionKey struct {
	name    string
	version uint32
}

type declaredAction struct {
	*pb.ActionDeclaration
	params *jsonschema.Resolved
	result *jsonschema.Resolved
}

// declarations 缓存当前 Session 已校验的声明；由 Process.mu 保护其发布，发布后只读。
type declarations struct {
	resources   *adapter.Definitions
	permissions map[string][]string // 每个已声明权限的传递闭包，含其自身
	actions     map[actionKey]declaredAction
}

// compileDeclarations 从已通过注册边界的声明编译权限闭包和 Schema，返回当前 Session 的只读快照。
func compileDeclarations(descriptor *pb.AdapterDescriptor) (declarations, error) {
	// 1. 编译事件和消息的递归资源规则，失败时不交付部分声明。
	result := declarations{permissions: make(map[string][]string), actions: make(map[actionKey]declaredAction)}
	var err error
	result.resources, err = adapter.CompileDefinitions(descriptor)
	if err != nil {
		return declarations{}, err
	}

	// 2. 展开已校验的权限图，使当前 Session 交付事件时只需合并闭包。
	graph := make(map[string][]string)
	for _, permission := range descriptor.GetPermissions() {
		graph[permission.GetName()] = permission.GetImplies()
	}

	// 注册边界已经保证无环且引用有效；在绑定时展开，交付只做集合合并。
	for name := range graph {
		seen := make(map[string]bool)
		var visit func(string)
		visit = func(name string) {
			if seen[name] {
				return
			}
			seen[name] = true
			for _, implied := range graph[name] {
				visit(implied)
			}
		}
		visit(name)
		for implied := range seen {
			result.permissions[name] = append(result.permissions[name], implied)
		}
		slices.Sort(result.permissions[name])
	}

	// 3. 冻结每个动作的版本、作用域及输入输出校验器，随 Session 一并发布。
	for _, action := range descriptor.GetActions() {
		resolved := make([]*jsonschema.Resolved, 0, 2)
		for _, raw := range []string{action.GetParamsSchemaJson(), action.GetResultSchemaJson()} {
			var schema jsonschema.Schema
			if err := json.Unmarshal([]byte(raw), &schema); err != nil {
				return declarations{}, fmt.Errorf("parse adapter action %q schema: %w", action.GetName(), err)
			}
			compiled, err := schema.Resolve(nil)
			if err != nil {
				return declarations{}, fmt.Errorf("resolve adapter action %q schema: %w", action.GetName(), err)
			}
			resolved = append(resolved, compiled)
		}
		result.actions[actionKey{action.GetName(), action.GetVersion()}] = declaredAction{ActionDeclaration: action, params: resolved[0], result: resolved[1]}
	}
	return result, nil
}

// platformPermissions 展开本 Session 已声明的权限，丢弃未知权限，返回排序去重后的名称。
func (p *Process) platformPermissions(instanceID string, permissions []string) []string {
	var expanded []string
	for _, name := range permissions {
		implied, declared := p.declarations.permissions[name]
		if !declared {
			slog.Warn(fmt.Sprintf("Discarded undeclared permission %s from instance %s of component %s", name, instanceID, p.opt.PluginID), "plugin_id", p.opt.PluginID, "instance_id", instanceID, "name", name)
			continue
		}
		expanded = append(expanded, implied...)
	}
	slices.Sort(expanded)
	return slices.Compact(expanded)
}
