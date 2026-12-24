package sdk

import (
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/sdk/internal/expr"
	"github.com/AlonaBot/AlonaBot/sdk/permission"
)

// Has reports whether the trusted actor satisfies the full user condition.
func (c *invocation) Has(p permission.Permission) bool {
	actor := c.actor
	if c.event != nil {
		actor = c.event.GetActor()
	}
	return expr.Has(expr.Tree(p), actor.GetPermissions())
}

// checkPermission validates all branches of a user condition.
func checkPermission(p permission.Permission) error {
	return validate.RoutePermission(&pb.RouteDescriptor{Kind: pb.RouteKind_ROUTE_KIND_COMMAND, Permission: expr.Tree(p)})
}
