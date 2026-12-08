// Package registry connects the root SDK's Session, registration and invocation
// state to the SDK's feature packages.
//
// [Session] and [Call] provide access to fixed Core services. [HTTPState] and
// [AdapterDispatch] hold route and adapter dispatch state for SDK startup.
package registry

// Access identifies a service access rule.
type Access int

const (
	AccessPrivate   Access = iota // Allows only the owning plugin.
	AccessAllowlist               // Allows the owning plugin and listed callers.
	AccessPublic                  // Allows any admitted plugin.
)
