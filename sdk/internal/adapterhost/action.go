package adapterhost

import (
	"github.com/AlonaBot/AlonaBot/sdk/internal/convert"
)

// ActionScope selects whether an action operates on a chat or an adapter account.
type ActionScope int

const (
	// ActionScopeUnspecified is the zero value. Registration rejects it.
	ActionScopeUnspecified ActionScope = iota
	// ActionScopeChat requires a chat destination.
	ActionScopeChat
	// ActionScopeAccount selects an adapter account. The handler receives an empty chat destination.
	ActionScopeAccount
)

// ActionDeclaration describes a typed action's identity, scope and JSON schemas.
type ActionDeclaration = convert.ActionDeclaration
