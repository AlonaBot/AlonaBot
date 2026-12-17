package registry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/internal/convert"
)

// ActionResult distinguishes no body, a typed zero and platform JSON.
type ActionResult[R any] struct {
	Value R
	Raw   json.RawMessage
}

// ActionBinding retains the instance type after the scope-specific handler has been checked.
type ActionBinding[I any] struct {
	declaration  convert.ActionDeclaration
	bindingError error
	call         func(I, context.Context, string, json.RawMessage) (json.RawMessage, *errcode.Error)
}

// BindAction erases the payload types only after the public scope-specific method has checked them.
func BindAction[I, P, R any](declaration convert.ActionDeclaration, missing bool, handler func(I, context.Context, string, P) (*ActionResult[R], error)) ActionBinding[I] {
	binding := ActionBinding[I]{declaration: declaration}
	if missing {
		binding.bindingError = fmt.Errorf("action %q version %d has a nil handler", declaration.Name(), declaration.Version())
		return binding
	}
	binding.call = func(instance I, ctx context.Context, to string, raw json.RawMessage) (json.RawMessage, *errcode.Error) {
		// 1. Decode only after Core has checked the action, version, target and permissions.
		var params P
		if err := json.Unmarshal(raw, &params); err != nil {
			return nil, errcode.InvalidArgument.New(err.Error())
		}
		result, err := handler(instance, ctx, to, params)
		var safe *errcode.Error
		if err != nil && !errors.As(err, &safe) {
			safe = errcode.Internal.New("platform action failed")
		}

		// 2. Prefer the original response. A nil result means no body, not an encoded zero.
		if result == nil {
			return nil, safe
		}
		if len(result.Raw) > 0 {
			return result.Raw, safe
		}
		encoded, err := json.Marshal(result.Value)
		if err != nil {
			if safe != nil {
				return nil, safe.Code.New(safe.Message + "; failed to encode action result")
			}
			return nil, errcode.Internal.New("failed to encode action result")
		}
		return encoded, safe
	}
	return binding
}

// Declaration returns the snapshot and any binding error for registry freeze.
func (b ActionBinding[I]) Declaration() (convert.ActionDeclaration, error) {
	return b.declaration, b.bindingError
}

// Invoke dispatches to the frozen handler.
func (b ActionBinding[I]) Invoke(i I, ctx context.Context, to string, raw json.RawMessage) (json.RawMessage, *errcode.Error) {
	return b.call(i, ctx, to, raw)
}
