package tool

import "github.com/AlonaBot/AlonaBot/sdk/permission"

// Descriptor declares a tool's short name, display text, default policy and access.
type Descriptor struct {
	Name          string
	Description   string
	DefaultPolicy Default
	Effect        Effect
	Access        Access
	Allowlist     []string
	Permission    permission.Permission
	Reentrant     bool
}
