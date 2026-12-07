package sdk

import (
	"fmt"
	"slices"

	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/sdk/permission"
)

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
