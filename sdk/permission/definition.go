package permission

import "slices"

// Declaration 保存平台权限、隐含权限与展示文案键。
type Declaration struct {
	Name     string
	Implies  []string
	LabelKey string
}

// Reference 提供权限名集合，供定义声明隐含关系。
type Reference interface{ Names() []string }

// Definition 绑定平台权限名称、隐含关系与文案键。
type Definition struct{ declaration Declaration }

// Platform declares a platform permission and uses its full name as the default label key.
//
//	moderator := permission.Platform("example.moderator").Implies(permission.ChatAdmin)
func Platform(name string) Definition {
	return Definition{declaration: Declaration{Name: name, LabelKey: name}}
}

// Implies 返回追加隐含权限后的定义副本。
func (d Definition) Implies(permissions ...Reference) Definition {
	d.declaration.Implies = slices.Clone(d.declaration.Implies)
	for _, permission := range permissions {
		d.declaration.Implies = append(d.declaration.Implies, permission.Names()...)
	}
	return d
}

// LabelKey 返回设置文案键后的定义副本。
func (d Definition) LabelKey(key string) Definition {
	d.declaration.LabelKey = key
	return d
}

// Names 返回权限名称的独立副本。
func (d Definition) Names() []string { return []string{d.declaration.Name} }

// Permission 返回供插件权限检查使用的权限集合。
func (d Definition) Permission() Permission { return PermissionName(d.declaration.Name) }

// Declaration 返回独立的权限注册声明。
func (d Definition) Declaration() Declaration {
	declaration := d.declaration
	declaration.Implies = slices.Clone(declaration.Implies)
	return declaration
}
