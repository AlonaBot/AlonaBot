package registry

// Access identifies a service access rule.
type Access int

const (
	AccessPrivate   Access = iota // Allows only the owning plugin.
	AccessAllowlist               // Allows the owning plugin and listed callers.
	AccessPublic                  // Allows any admitted plugin.
)
