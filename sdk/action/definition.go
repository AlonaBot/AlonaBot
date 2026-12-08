package action

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/AlonaBot/AlonaBot/sdk/adapter"
	"github.com/AlonaBot/AlonaBot/sdk/internal/convert"
)

// Scope identifies an action's destination as a chat or an adapter account.
type Scope = adapter.ActionScope

const (
	// ScopeChat requires a chat destination.
	ScopeChat = adapter.ActionScopeChat
	// ScopeAccount selects an adapter account without a chat.
	ScopeAccount = adapter.ActionScopeAccount
)

// Definition binds an action name, version and scope to its Go parameter and result types.
type Definition[P, R any] struct {
	name    string
	version uint32
	scope   Scope
}

// Result contains the decoded action result and its original JSON.
type Result[R any] = adapter.ActionResult[R]

// Action declares a typed action with its name, version and scope.
//
// Declare an action that operates on a chat.
//
//	restrict := action.Action[RestrictParams, RestrictResult]("shop.restrict", 1, action.ScopeChat)
//
// Declare an action that targets a platform account independently of any chat.
//
//	status := action.Action[StatusParams, StatusResult]("shop.status", 1, action.ScopeAccount)
//
// Register the full adapter-prefixed name and nonzero version with adapter.HandleAction.
// P must be a struct. Registration reports an invalid scope or a schema it cannot derive.
func Action[P, R any](name string, version uint32, scope Scope) Definition[P, R] {
	return Definition[P, R]{name: name, version: version, scope: scope}
}

// Declaration derives the schemas and registration identity used by [adapter.HandleAction].
func (d Definition[P, R]) Declaration() adapter.ActionDeclaration {
	return convert.DeclareAction[P, R](d.name, d.version, int(d.scope))
}

// EncodeParams marshals params as JSON and returns any encoding error.
func (d Definition[P, R]) EncodeParams(params P) (json.RawMessage, error) {
	return json.Marshal(params)
}

// DecodeParams unmarshals data into P and returns any JSON decoding error.
func (d Definition[P, R]) DecodeParams(data json.RawMessage) (P, error) {
	var value P
	err := json.Unmarshal(data, &value)
	return value, err
}

// EncodeResult marshals result as JSON and returns any encoding error.
func (d Definition[P, R]) EncodeResult(result R) (json.RawMessage, error) {
	return json.Marshal(result)
}

// Call executes the action and preserves its raw result, decoded value, and any error.
//
//	result, err := restrict.Call(c, c.Session(), RestrictParams{UserID: "42"})
//
// With an SDK handler caller and an empty to, Core uses the handler's instance
// when available. A chat action on that instance also uses the handler's
// default chat, returning NO_DEFAULT_TARGET if it has none. If the handler
// has no instance, an empty to follows the same rules as [Client.CallAction].
// See Action targets and errors in the package documentation.
//
// If caller returns no JSON, Call returns a nil result and the caller's error,
// if any. Check err even when result is present. If decoding fails, Raw remains
// available and the error preserves both the call and decoding failures.
func (d Definition[P, R]) Call(caller Caller, to string, params P) (*Result[R], error) {
	// 1. Keep any result returned alongside a platform error.
	raw, callErr := d.callRaw(caller, to, params)
	if len(raw) == 0 {
		return nil, callErr
	}

	// 2. Preserve the raw result and both causes when decoding fails.
	result, decodeErr := fromRaw[R](raw)
	return result, errors.Join(callErr, decodeErr)
}

// callRaw executes the action and preserves its raw JSON result and any error.
func (d Definition[P, R]) callRaw(caller Caller, to string, params P) (json.RawMessage, error) {
	// 1. Encode the typed action parameters before calling the platform.
	raw, err := d.EncodeParams(params)
	if err != nil {
		return nil, fmt.Errorf("encode action %q params: %w", d.name, err)
	}

	// 2. Return the platform response with any error.
	return caller.CallAction(to, d.name, d.version, raw)
}

// Value wraps a result for an adapter action handler to return.
//
//	return action.Value(RestrictResult{Applied: true}), nil
//
// The registry encodes value as JSON when it builds the response.
func Value[R any](value R) *Result[R] { return &Result[R]{Value: value} }

// fromRaw decodes an action result and preserves the full raw payload if decoding fails.
func fromRaw[R any](raw json.RawMessage) (*Result[R], error) {
	result := &Result[R]{Raw: raw}
	if err := json.Unmarshal(raw, &result.Value); err != nil {
		return result, fmt.Errorf("decode action result: %w", err)
	}

	return result, nil
}
