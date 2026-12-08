// Package errcode classifies SDK and Core call failures.
//
// Use [Of] to classify an error even after wrapping it. Use [Code.New] or
// [Code.Errorf] to return a classified error from a handler.
//
// See [Error reference].
//
// [Error reference]: https://alonabot.github.io/en/docs/reference/errors#error-reference
package errcode

import (
	"errors"
	"fmt"
	"strconv"
)

// Code represents a protocol error code. Zero means no classified error.
type Code int32

const (
	// InvalidArgument identifies invalid input.
	InvalidArgument Code = iota + 1
	// Unauthenticated identifies a missing or invalid identity.
	Unauthenticated
	// PermissionDenied identifies an authorization failure.
	PermissionDenied
	// NotFound identifies a missing target.
	NotFound
	// AlreadyExists identifies a conflicting existing target.
	AlreadyExists
	// FailedPrecondition identifies a call in an incompatible state.
	FailedPrecondition
	// Unsupported identifies an unsupported operation.
	Unsupported
	// ResourceExhausted identifies an exhausted resource or quota.
	ResourceExhausted
	// DeadlineExceeded identifies an expired call deadline.
	DeadlineExceeded
	// Cancelled identifies a canceled call.
	Cancelled
	// Unavailable identifies a service that is currently unavailable.
	Unavailable
	// Internal identifies an internal failure.
	Internal
	// ProtocolError identifies a wire protocol failure.
	ProtocolError
	// CallCycle identifies a cycle in the call chain.
	CallCycle
	// PluginNotReady identifies activation failure after OnReady returns an error.
	PluginNotReady
	// NoDefaultTarget identifies a call without a default send target.
	NoDefaultTarget
	// NeedsManualMigration identifies a database change that requires manual migration.
	NeedsManualMigration
)

var names = [...]string{
	"ERROR_CODE_UNSPECIFIED", "ERROR_CODE_INVALID_ARGUMENT", "ERROR_CODE_UNAUTHENTICATED",
	"ERROR_CODE_PERMISSION_DENIED", "ERROR_CODE_NOT_FOUND", "ERROR_CODE_ALREADY_EXISTS",
	"ERROR_CODE_FAILED_PRECONDITION", "ERROR_CODE_UNSUPPORTED", "ERROR_CODE_RESOURCE_EXHAUSTED",
	"ERROR_CODE_DEADLINE_EXCEEDED", "ERROR_CODE_CANCELLED", "ERROR_CODE_UNAVAILABLE",
	"ERROR_CODE_INTERNAL", "ERROR_CODE_PROTOCOL_ERROR", "ERROR_CODE_CALL_CYCLE",
	"ERROR_CODE_PLUGIN_NOT_READY", "ERROR_CODE_NO_DEFAULT_TARGET", "ERROR_CODE_NEEDS_MANUAL_MIGRATION",
}

// String returns the protocol enum name, or the decimal number for an unknown code.
func (c Code) String() string {
	if c >= 0 && int(c) < len(names) {
		return names[c]
	}
	return strconv.FormatInt(int64(c), 10)
}

// Error holds a code and a message safe to expose to callers.
type Error struct {
	Code    Code
	Message string
}

// Error formats the protocol code and message.
func (e *Error) Error() string { return e.Code.String() + ": " + e.Message }

// New returns an error with this code and the supplied message.
//
//	return errcode.NotFound.New("note not found")
func (c Code) New(message string) *Error { return &Error{Code: c, Message: message} }

// Errorf formats a message for an error with this code.
//
//	return errcode.InvalidArgument.Errorf("invalid page size %d", size)
func (c Code) Errorf(format string, args ...any) *Error {
	return c.New(fmt.Sprintf(format, args...))
}

// Of returns the first SDK error code found by errors.As, or zero if none is present.
//
// Choose a fallback for a specific SDK error and propagate other errors.
//
//	if errcode.Of(err) == errcode.Unsupported {
//		return c.Reply("This chat does not support editing.")
//	}
//	return err
//
// Look through a wrapped error before deciding whether a missing record is expected.
//
//	if err == nil {
//		return nil
//	}
//	wrapped := fmt.Errorf("load ticket: %w", err)
//	if errcode.Of(wrapped) == errcode.NotFound {
//		return c.Reply("That ticket no longer exists.")
//	}
//	return wrapped
//
// It also returns zero for a nil error and for a nil *Error returned as error.
func Of(err error) Code {
	var public *Error
	if errors.As(err, &public) && public != nil { // A nil *Error returned as error still matches.
		return public.Code
	}
	return 0
}
