package adapter

import "encoding/json"

// ActionResult carries the decoded value and the platform's original JSON. When Raw is nonempty, the registry sends it in preference to encoding Value.
type ActionResult[R any] struct {
	Value R
	Raw   json.RawMessage
}

// ActionDefinition declares a platform action, its parameter codec, and its result encoder.
type ActionDefinition[P, R any] interface {
	Declaration() ActionDeclaration
	EncodeParams(params P) (json.RawMessage, error)
	DecodeParams(data json.RawMessage) (P, error)
	EncodeResult(result R) (json.RawMessage, error)
}

// EventDefinition supplies an extension event declaration for registration.
type EventDefinition interface {
	Declaration() EventDeclaration
}

// PermissionDefinition supplies a platform permission declaration for registration.
type PermissionDefinition interface {
	Declaration() PermissionDeclaration
}
