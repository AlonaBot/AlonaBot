// Package request declares HTTP permissions for component routes.
package request

import (
	"context"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/sdk/internal/expr"
)

// Head exposes the method, component path, raw query, remote address and a private header copy.
type Head = expr.Head

// Decision defaults to denial. A zero denial status means HTTP 403.
type Decision = expr.Decision
type condition = expr.RequestCondition

// Condition controls HTTP admission. The zero value is invalid.
type Condition struct{ condition }

var (
	// Anyone permits public requests without a management grant.
	Anyone = Condition{expr.Seal(expr.Request(expr.Anyone(), nil))}
	// OwnPage requires an authenticated bridge request from this component.
	OwnPage = leaf(pb.RequestPermission_REQUEST_PERMISSION_OWN_PAGE, nil)
	// WebUI requires an authenticated management session.
	WebUI = leaf(pb.RequestPermission_REQUEST_PERMISSION_WEB_UI, nil)
)

// leaf binds an optional callback at registration time.
func leaf(kind pb.RequestPermission, fn expr.Check) Condition {
	return Condition{expr.Seal(expr.Request(&pb.Permission{Node: &pb.Permission_Request{Request: kind}}, fn))}
}

// Check evaluates an unresolved request without consuming its body. The header copy
// includes platform Authorization but excludes management and proxy credentials.
// An error stops evaluation and returns HTTP 500.
//
//	p.HTTP("POST", "/callback").Permission(request.Check(verify)).Handle(callback)
//
// See https://alonabot.github.io/en/docs/advanced/http#urls-authentication-and-admin-grants.
func Check(fn func(context.Context, Head) (Decision, error)) Condition {
	if fn == nil {
		return Condition{}
	}
	return leaf(pb.RequestPermission_REQUEST_PERMISSION_CHECK, fn)
}

// And requires every condition.
func (c Condition) And(rest ...Condition) Condition { return c.join(true, rest) }

// Or admits a request satisfying any condition.
func (c Condition) Or(rest ...Condition) Condition { return c.join(false, rest) }

// join keeps nested conditions in declaration order.
func (c Condition) join(all bool, rest []Condition) Condition {
	children := make([]expr.HTTP, len(rest))
	for i, v := range rest {
		children[i] = expr.RequestTree(v)
	}
	return Condition{expr.Seal(expr.JoinHTTP(all, expr.RequestTree(c), children))}
}
