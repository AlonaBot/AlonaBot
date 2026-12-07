package action

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/AlonaBot/AlonaBot/sdk/adapter"
	"github.com/AlonaBot/AlonaBot/sdk/internal/convert"
	"github.com/AlonaBot/AlonaBot/sdk/send"
)

// Scope 指定动作针对会话或账号。
type Scope = adapter.ActionScope

const (
	// ScopeChat 要求提供会话目标。
	ScopeChat = adapter.ActionScopeChat
	// ScopeAccount 仅要求账号实例。
	ScopeAccount = adapter.ActionScopeAccount
)

// Definition 绑定动作身份、参数类型与结果类型。
type Definition[P, R any] struct {
	name    string
	version uint32
	scope   Scope
}

// Result 保留动作结果值与 JSON 原文。
type Result[R any] = adapter.ActionResult[R]

// Action declares a typed action with its name, version and scope.
//
//	restrict := action.Action[RestrictParams, RestrictResult]("telegram.restrict", 1, action.ScopeChat)
func Action[P, R any](name string, version uint32, scope Scope) Definition[P, R] {
	return Definition[P, R]{name: name, version: version, scope: scope}
}

// Declaration 推导动作的注册声明。
func (d Definition[P, R]) Declaration() adapter.ActionDeclaration {
	return convert.DeclareAction[P, R](d.name, d.version, int(d.scope))
}

// EncodeParams 编码类型化动作参数。
func (d Definition[P, R]) EncodeParams(params P) (json.RawMessage, error) {
	return json.Marshal(params)
}

// DecodeParams 解码动作参数，保留解码错误。
func (d Definition[P, R]) DecodeParams(data json.RawMessage) (P, error) {
	var value P
	err := json.Unmarshal(data, &value)
	return value, err
}

// EncodeResult 编码类型化动作结果。
func (d Definition[P, R]) EncodeResult(result R) (json.RawMessage, error) {
	return json.Marshal(result)
}

// Call executes the action and preserves its raw result, decoded value, and any error.
//
//	result, err := definition.Call(c, session, params, send.Via("bot"))
func (d Definition[P, R]) Call(caller Caller, to string, params P, opts ...send.TargetOption) (*Result[R], error) {
	// 1. Keep any result returned alongside a platform error.
	raw, callErr := d.callRaw(caller, to, params, opts...)
	if len(raw) == 0 {
		return nil, callErr
	}

	// 2. Preserve the raw result and both causes when decoding fails.
	result, decodeErr := fromRaw[R](raw)
	return result, errors.Join(callErr, decodeErr)
}

// callRaw executes the action and preserves its raw JSON result and any error.
func (d Definition[P, R]) callRaw(caller Caller, to string, params P, opts ...send.TargetOption) (json.RawMessage, error) {
	// 1. Encode the typed action parameters before calling the platform.
	raw, err := d.EncodeParams(params)
	if err != nil {
		return nil, fmt.Errorf("encode action %q params: %w", d.name, err)
	}

	// 2. Return the platform response with any error.
	return caller.CallAction(to, d.name, d.version, raw, opts...)
}

// Value 构造只有类型化值的动作结果。
func Value[R any](value R) *Result[R] { return &Result[R]{Value: value} }

// fromRaw decodes an action result and preserves the full raw payload if decoding fails.
func fromRaw[R any](raw json.RawMessage) (*Result[R], error) {
	result := &Result[R]{Raw: raw}
	if err := json.Unmarshal(raw, &result.Value); err != nil {
		return result, fmt.Errorf("decode action result: %w", err)
	}

	return result, nil
}
