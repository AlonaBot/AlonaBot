package registry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/internal/convert"
)

// ActionResult distinguishes a missing body (a nil pointer) from a typed
// zero value. A nonempty Raw is authoritative on the wire; the handler
// must supply a complete response, not just the fields missing from Value.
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

// BindAction retains the instance type while erasing the checked payload
// types for the dispatch table. A missing handler records a freeze error
// without creating a callable binding. For valid handlers, a typed safe
// error and a partial response may cross the wire together.
func BindAction[I, P, R any](declaration convert.ActionDeclaration, missing bool, handler func(I, context.Context, string, P) (*ActionResult[R], error)) ActionBinding[I] {
	binding := ActionBinding[I]{declaration: declaration}
	if missing {
		binding.bindingError = fmt.Errorf("action %q version %d has a nil handler", declaration.Name(), declaration.Version())
		return binding
	}
	binding.call = func(instance I, ctx context.Context, to string, raw json.RawMessage) (json.RawMessage, *errcode.Error) {
		// 1. Reject malformed JSON before invoking the typed handler. The host owns target and permission checks.
		var params P
		if err := json.Unmarshal(raw, &params); err != nil {
			return nil, errcode.InvalidArgument.New(err.Error())
		}

		// 2. Invoke the platform handler. Replace ordinary errors with a safe message, but keep any body it supplied.
		result, err := handler(instance, ctx, to, params)
		var safe *errcode.Error
		if err != nil && !errors.As(err, &safe) {
			safe = errcode.Internal.New("platform action failed")
		}

		// 3. Use raw response bytes when available. If the platform sent no body, do not encode an artificial zero value.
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

// Invoke dispatches with the instance and destination selected by the host.
// Call only after Declaration has returned no error. It does not repeat
// Core's authorization checks or infer a target from the payload.
func (b ActionBinding[I]) Invoke(i I, ctx context.Context, to string, raw json.RawMessage) (json.RawMessage, *errcode.Error) {
	return b.call(i, ctx, to, raw)
}
