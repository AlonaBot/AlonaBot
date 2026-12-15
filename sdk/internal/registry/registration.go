// Package registry holds the SDK runtime registration and state shared by the
// root SDK and its feature packages.
//
// [Component] carries the component Session, activation and profile state;
// [Ready], [Call] and [ProtoSpec] reach Core services through the active
// Session, and [WithParent] tracks the invocation that issued a call. [Logger]
// and [Translate] bind logging and i18n to that invocation. [PrepareConfig] validates
// configuration against its schema and [Config] reads the prepared values.
// [HTTPState] and [AdapterDispatch] hold route and adapter dispatch state for
// SDK startup.
package registry

// Access identifies a service access rule.
type Access int

const (
	AccessPrivate   Access = iota // Allows only the owning plugin.
	AccessAllowlist               // Allows the owning plugin and listed callers.
	AccessPublic                  // Allows any admitted plugin.
)
