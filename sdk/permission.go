package sdk

import (
	"fmt"
	"slices"

	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/sdk/permission"
)

// Permission 保留权限集合的类型身份。
//
// Deprecated: 使用 permission.Permission。
type Permission = permission.Permission

var (
	// Anyone 允许没有 Actor 的事件。
	//
	// Deprecated: 使用 permission.Anyone。
	Anyone = permission.Anyone
	// User 要求可信 Actor。
	//
	// Deprecated: 使用 permission.User。
	User = permission.User
	// Admin 要求 Core 管理员权限。
	//
	// Deprecated: 使用 permission.Admin。
	Admin = permission.Admin
	// ChatAdmin 要求会话管理员权限。
	//
	// Deprecated: 使用 permission.ChatAdmin。
	ChatAdmin = permission.ChatAdmin
)

// PermissionName 构造权限名。
//
// Deprecated: 使用 permission.PermissionName。
func PermissionName(name string) permission.Permission { return permission.PermissionName(name) }

// Has 检查当前 Actor 是否具有集合中的任一权限；空集合始终满足。
func (c *invocation) Has(p permission.Permission) bool {
	names := p.Names()
	if len(names) == 0 {
		return true
	}
	actor := c.actor
	if c.event != nil {
		actor = c.event.GetActor()
	}
	for _, name := range actor.GetPermissions() {
		if slices.Contains(names, name) {
			return true
		}
	}
	return false
}

// checkPermission 报告权限集合中首个格式无效的名称；空集合有效。
func checkPermission(p permission.Permission) error {
	for _, name := range p.Names() {
		if !validate.IsPermissionName(name) {
			return fmt.Errorf("invalid permission name %q", name)
		}
	}
	return nil
}
