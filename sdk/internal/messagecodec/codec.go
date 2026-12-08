// Package messagecodec derives schemas for SDK payloads and preserves message construction errors.
//
// [Schema] is shared by adapter definitions. [NewButton] and [Error] bridge message construction and protocol encoding.
package messagecodec

import native "github.com/AlonaBot/AlonaBot/contracts/message"

// NewButton builds a button and retains any original value encoding error for send validation.
func NewButton(action, label, value string, err error) native.Button {
	return native.NewButton(action, label, value, err)
}

// Error returns the error saved when a segment was built, if any.
func Error(segment any) error { return native.Error(segment) }
