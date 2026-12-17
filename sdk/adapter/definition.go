package adapter

import (
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
)

// ActionResult carries the decoded value and the platform's original JSON. When Raw is nonempty, the registry sends it in preference to encoding Value.
type ActionResult[R any] = registry.ActionResult[R]

// ActionDefinition exposes a shared action's schema to a test harness.
type ActionDefinition interface {
	Declaration() ActionDeclaration
}

// EventDefinition supplies an extension event declaration for registration.
type EventDefinition interface {
	Declaration() EventDeclaration
}

// PermissionDefinition supplies a platform permission declaration for registration.
type PermissionDefinition interface {
	Declaration() PermissionDeclaration
}
