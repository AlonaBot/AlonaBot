// Package caller declares RPC and tool permissions.
package caller

import (
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/sdk/internal/expr"
)

// Operand accepts a caller condition or a user permission.
type Operand interface{ expr.Operand }
type condition = expr.Caller

// Condition requires a caller on every successful path. Its zero value is invalid.
type Condition struct{ condition }

var (
	// Self admits Core and the provider.
	Self = leaf(&pb.CallerPermission{Match: &pb.CallerPermission_Self{Self: true}})
	// Any admits every caller.
	Any = leaf(&pb.CallerPermission{Match: &pb.CallerPermission_Any{Any: true}})
)

// leaf wraps a direct caller test.
func leaf(c *pb.CallerPermission) Condition {
	return Condition{expr.ForCaller(&pb.Permission{Node: &pb.Permission_Caller{Caller: c}})}
}

// ID admits one plugin or the current Agent via "@agent".
//
//	p.RPC(method).Permission(caller.ID("reports")).Handle(query)
func ID(id string) Condition {
	return leaf(&pb.CallerPermission{Match: &pb.CallerPermission_Id{Id: id}})
}

// And requires this condition and every operand.
//
//	p.Tool("delete").Permission(caller.ID("@agent").And(permission.Admin)).Description("Delete").Handle(remove)
func (c Condition) And(rest ...Operand) Condition {
	return Condition{expr.ForCaller(expr.Join(true, c, rest))}
}

// Or accepts this condition or any operand. Each successful path must include a caller test.
//
//	p.RPC(method).Permission(caller.ID("reports").Or(caller.ID("audit"))).Handle(query)
func (c Condition) Or(rest ...Operand) Condition {
	return Condition{expr.ForCaller(expr.Join(false, c, rest))}
}
