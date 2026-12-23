package adapter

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
