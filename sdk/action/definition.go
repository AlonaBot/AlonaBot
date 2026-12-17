package action

import (
	"encoding/json"
	"errors"
	"fmt"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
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

// Definition stores the shared wire identity and payload types of an action.
// Start with [Chat] or [Account]. These builder methods return a new value.
// Use the final value for both the handler registration and the client call,
// so both refer to the same action name and version.
type Definition[P, R any] struct {
	prefix      adapter.Namespace
	name        string
	description string
	example     string
	exampleErr  error
	effect      pb.ToolEffect
	version     uint32
	scope       Scope
}

// Result carries the decoded value and the platform's original JSON.
// A nil *Result means the platform returned no body. A body containing JSON
// null still has a result. If decoding fails, Raw still contains the body.
type Result[R any] = adapter.ActionResult[R]

// LocalName returns the native operation name without its namespace prefix.
func (d Definition[P, R]) LocalName() string { return d.name }

// Declaration snapshots the schemas and discovery metadata for this action.
//
//	decl := def.Declaration()
//
// Parameter and result type inference errors are reported during
// registration. Producing a declaration does not register the handler.
func (d Definition[P, R]) Declaration() adapter.ActionDeclaration {
	return convert.DeclareAction[P, R](d.prefix.Qualify(d.name), d.version, int(d.scope)).Describe(d.description, d.example, d.effect, d.exampleErr)
}

// EncodeParams marshals params without calling the platform.
//
//	raw, err := def.EncodeParams(params)
//
// Encoding success does not imply that the target permits the action or
// that the request satisfies constraints enforced by Core.
func (d Definition[P, R]) EncodeParams(params P) (json.RawMessage, error) {
	return json.Marshal(params)
}

// Call returns the decoded value alongside any call or decoding error.
//
//	value, err := def.Call(caller, params)
//
// A missing response yields the zero value of R. Use [Definition.CallRaw]
// to distinguish that case from a valid zero or inspect undecoded data.
//
// See [Declare and discover an action].
//
// [Declare and discover an action]: https://alonabot.github.io/en/docs/develop/adapter#declare-and-discover-an-action
func (d Definition[P, R]) Call(caller Caller, params P) (R, error) {
	result, err := d.CallRaw(caller, params)
	if result == nil {
		var zero R
		return zero, err
	}
	return result.Value, err
}

// CallRaw preserves the platform response even when the action reports an error.
//
//	result, err := def.CallRaw(caller, params)
//	if result != nil {
//		raw = result.Raw
//	}
//
// The caller selects the target. In a handler this normally means the
// current conversation or account. Background calls follow [Client.CallAction].
// A parameter encoding error stops the request before dispatch.
//
// If the platform returned no JSON, the result is nil. If it returned a
// body, Raw keeps it even when decoding fails. Check err before using Value.
// The error can include both the platform error and the JSON decoding error.
//
// See [Declare and discover an action].
//
// [Declare and discover an action]: https://alonabot.github.io/en/docs/develop/adapter#declare-and-discover-an-action
func (d Definition[P, R]) CallRaw(caller Caller, params P) (*Result[R], error) {
	// 1. Keep any result returned alongside a platform error.
	raw, callErr := d.callRaw(caller, params)
	if len(raw) == 0 {
		return nil, callErr
	}

	// 2. Preserve the raw result and both causes when decoding fails.
	result, decodeErr := fromRaw[R](raw)
	return result, errors.Join(callErr, decodeErr)
}

// callRaw executes the action and preserves its raw JSON result and any error.
func (d Definition[P, R]) callRaw(caller Caller, params P) (json.RawMessage, error) {
	// 1. Encode the typed action parameters before calling the platform.
	raw, err := d.EncodeParams(params)
	if err != nil {
		return nil, fmt.Errorf("encode action %q params: %w", d.name, err)
	}

	// 2. Return the platform response with any error.
	return caller.CallAction("", d.prefix.Qualify(d.name), d.version, raw)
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
