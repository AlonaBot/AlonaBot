// Package permission declares the actor permissions accepted by routes.
//
// See [Permissions and rules].
//
// [Permissions and rules]: https://alonabot.github.io/en/docs/advanced/permissions
package permission

import "slices"

// Permission holds an immutable set of accepted permission names.
// An empty set has no actor permission requirement. A nonempty set requires any one name.
type Permission struct{ names []string }

var (
	// Anyone imposes no actor permission requirement.
	Anyone Permission
	// User requires a trusted actor.
	User = PermissionName("user")
	// Admin requires Core administrator permission.
	Admin = PermissionName("admin")
	// ChatAdmin requires the platform to identify the user as a chat administrator. Telegram and OneBot 11 support it.
	ChatAdmin = PermissionName("chat_admin")
)

// PermissionName accepts a single permission by its name.
//
//	moderator := permission.PermissionName("example.moderator")
//
// Registration rejects invalid names.
func PermissionName(name string) Permission { return Permission{names: []string{name}} }

// Or returns the union of the permission names as a sorted set.
//
// Accept either kind of administrator.
//
//	required := permission.Admin.Or(permission.ChatAdmin)
//	p.Command("review").Permission(required).Handle(func(c *sdk.CommandContext) error {
//		return c.Reply("No pending reports.")
//	})
//
// Accept a permission provided by your platform alongside a Core permission.
//
//	moderator := permission.Platform("shop.moderator")
//	required := moderator.Permission().Or(permission.Admin)
//	p.Command("refund").Permission(required).Handle(func(c *sdk.CommandContext) error {
//		return c.Reply("No pending refunds.")
//	})
//
// Empty sets contribute no names. The result has no actor permission
// requirement only if every input set is empty.
func (p Permission) Or(others ...Permission) Permission {
	names := p.Names()
	for _, other := range others {
		names = append(names, other.names...)
	}
	slices.Sort(names)
	return Permission{names: slices.Compact(names)}
}

// Names returns an independent copy of the permission names.
func (p Permission) Names() []string { return slices.Clone(p.names) }
