package permission

import "slices"

// Declaration describes a platform permission, the permissions it implies and its display label key.
type Declaration struct {
	Name     string
	Implies  []string
	LabelKey string
}

// Reference supplies the names that another permission may imply.
type Reference interface{ Names() []string }

// Definition builds a platform permission declaration. Register it on the adapter and use [Definition.Permission] when applying it to a plugin route.
type Definition struct{ declaration Declaration }

// Platform declares a platform permission and uses its full name as the default label key.
//
//	moderator := permission.Platform("example.moderator").Implies(permission.ChatAdmin)
//
// Use the registering adapter ID followed by a dot and a nonempty name made
// of lowercase ASCII letters, digits or underscores. Registration also
// requires a nonempty label key.
func Platform(name string) Definition {
	return Definition{declaration: Declaration{Name: name, LabelKey: name}}
}

// Implies returns a copy that also grants the supplied permissions when an actor has this permission.
//
//	moderator = moderator.Implies(permission.ChatAdmin)
//
// Each name must be declared in the same adapter descriptor or be
// [ChatAdmin]. Registration rejects self-references and cycles.
func (d Definition) Implies(permissions ...Reference) Definition {
	d.declaration.Implies = slices.Clone(d.declaration.Implies)
	for _, permission := range permissions {
		d.declaration.Implies = append(d.declaration.Implies, permission.Names()...)
	}
	return d
}

// LabelKey returns a copy with a different translation key for the display label.
//
//	moderator = moderator.LabelKey("permission.moderator")
//
// Registration requires a nonempty key.
func (d Definition) LabelKey(key string) Definition {
	d.declaration.LabelKey = key
	return d
}

// Names returns a fresh slice containing the platform permission name.
func (d Definition) Names() []string { return []string{d.declaration.Name} }

// Permission returns a route requirement for this platform permission.
//
//	moderator := permission.Platform("shop.moderator")
//	p.Command("review").Permission(moderator.Permission()).Handle(func(c *sdk.CommandContext) error {
//		return c.Reply("No pending reports.")
//	})
func (d Definition) Permission() Permission { return PermissionName(d.declaration.Name) }

// Declaration returns an independent copy for adapter registration.
func (d Definition) Declaration() Declaration {
	declaration := d.declaration
	declaration.Implies = slices.Clone(declaration.Implies)
	return declaration
}
