// Package permission declares the actor permissions accepted by routes.
//
// See [Permissions and rules].
//
// [Permissions and rules]: https://alonabot.github.io/en/docs/advanced/permissions
package permission

import (
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/sdk/internal/expr"
)

type user = expr.User

// Permission is an immutable user condition. Its zero value accepts anyone.
type Permission struct{ user }

var (
	// Anyone imposes no actor permission requirement.
	Anyone Permission
	// User requires a trusted actor.
	User = Named("user")
	// Admin requires Core administrator permission.
	Admin = Named("admin")
	// ChatAdmin requires the platform to identify the user as a chat administrator. Telegram and OneBot 11 support it.
	ChatAdmin = Named("chat_admin")
)

// Named accepts a single permission by its name.
//
//	moderator := permission.Named("example.moderator")
//
// Registration rejects invalid names.
func Named(name string) Permission {
	return Permission{expr.ForUser(&pb.Permission{Node: &pb.Permission_User{User: name}})}
}

// Or accepts any operand, including Anyone.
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
func (p Permission) Or(rest ...Permission) Permission {
	return Permission{expr.ForUser(expr.Join(false, p, rest))}
}

// And requires all operands.
//
//	p.Command("review").Permission(permission.Admin.And(permission.ChatAdmin)).Handle(review)
func (p Permission) And(rest ...Permission) Permission {
	return Permission{expr.ForUser(expr.Join(true, p, rest))}
}

// Name returns the single permission name, or an empty string for a group or Anyone.
func (p Permission) Name() string { return expr.Tree(p).GetUser() }
