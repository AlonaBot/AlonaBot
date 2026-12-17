package adapter

import "github.com/AlonaBot/AlonaBot/sdk/internal/adapterhost"

// ActionScope identifies a chat or account operation.
type ActionScope = adapterhost.ActionScope

const (
	// ActionScopeUnspecified is rejected during registry freeze.
	ActionScopeUnspecified = adapterhost.ActionScopeUnspecified
	// ActionScopeChat requires a verified chat target.
	ActionScopeChat = adapterhost.ActionScopeChat
	// ActionScopeAccount executes against one account without a chat.
	ActionScopeAccount = adapterhost.ActionScopeAccount
)

// ActionDeclaration holds the action identity, scope and JSON schemas.
type ActionDeclaration = adapterhost.ActionDeclaration
