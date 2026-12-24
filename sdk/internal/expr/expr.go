// Package expr keeps registration trees private to the SDK.
package expr

import (
	"slices"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
)

// Operand seals user and caller conditions to SDK implementations.
type Operand interface{ tree() *pb.Permission }

// Caller leaves a missing condition invalid.
type Caller struct{ root *pb.Permission }

func (c Caller) tree() *pb.Permission { return c.root }

// User treats the zero value as unrestricted.
type User struct{ root *pb.Permission }

func (u User) tree() *pb.Permission {
	if u.root == nil {
		return Anyone()
	}
	return u.root
}

// Anyone creates an unrestricted leaf.
func Anyone() *pb.Permission { return &pb.Permission{Node: &pb.Permission_Anyone{Anyone: true}} }

// Tree returns the immutable tree for registration.
func Tree(p Operand) *pb.Permission {
	if p == nil {
		return nil
	}
	return p.tree()
}

// Join preserves the receiver as the first subtree.
func Join[T Operand](all bool, first Operand, rest []T) *pb.Permission {
	children := []*pb.Permission{Tree(first)}
	for _, p := range rest {
		children = append(children, Tree(p))
	}
	return Group(all, children)
}

// Group keeps the source order of operands.
func Group(all bool, children []*pb.Permission) *pb.Permission {
	g := &pb.PermissionGroup{Children: children}
	if all {
		return &pb.Permission{Node: &pb.Permission_All{All: g}}
	}
	return &pb.Permission{Node: &pb.Permission_Any{Any: g}}
}

// Has checks a trusted actor against a user expression.
func Has(p *pb.Permission, granted []string) bool {
	switch n := p.GetNode().(type) {
	case *pb.Permission_Anyone:
		return n.Anyone
	case *pb.Permission_User:
		return slices.Contains(granted, n.User)
	case *pb.Permission_All:
		for _, child := range n.All.Children {
			if !Has(child, granted) {
				return false
			}
		}
		return true
	case *pb.Permission_Any:
		for _, child := range n.Any.Children {
			if Has(child, granted) {
				return true
			}
		}
	}
	return false
}

// ForUser hides the wire representation from plugin code.
func ForUser(p *pb.Permission) User { return User{p} }

// ForCaller hides the wire representation from plugin code.
func ForCaller(p *pb.Permission) Caller { return Caller{p} }
