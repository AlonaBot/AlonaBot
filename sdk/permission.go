package sdk

import (
	"fmt"
	"slices"

	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/sdk/permission"
)

// Has reports whether the trusted actor satisfies any requested permission. An empty requirement always passes.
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

// checkPermission rejects the first invalid permission name and accepts an empty requirement.
func checkPermission(p permission.Permission) error {
	for _, name := range p.Names() {
		if !validate.IsPermissionName(name) {
			return fmt.Errorf("invalid permission name %q", name)
		}
	}
	return nil
}
