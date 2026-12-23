// Package format declares platform-specific message segments and their native codecs.
package format

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"

	native "github.com/AlonaBot/AlonaBot/contracts/message"
	"github.com/AlonaBot/AlonaBot/sdk/internal/messagecodec"
	"github.com/AlonaBot/AlonaBot/sdk/internal/platform"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

// defaultVersion is used when an extension declares no explicit version.
const defaultVersion = 1

// Definition binds an adapter's format name and version to a Go payload type
// and optional discovery metadata. Builder methods return a modified copy;
// retain that copy before registering or exporting it.
type Definition[T any] struct {
	namespace    string
	key          message.FormatKey
	description  string
	example      json.RawMessage // JSON snapshot captured by Example.
	exampleError error           // Encoding failure from the latest Example call.
}

// Define declares a version 1 format in a platform namespace.
//
//	face := format.Define[Face](onebot)
//
// ns supplies the adapter ID and must not be nil. T must be a struct. The
// default local name is the type's snake_case name. Call [Definition.Name]
// when several formats share a payload type or need an explicit wire name.
//
// See [Declare message formats].
//
// [Declare message formats]: https://alonabot.github.io/en/docs/develop/adapter-messaging#declare-message-formats
func Define[T any](ns interface{ AdapterID() string }) Definition[T] {
	return Definition[T]{namespace: ns.AdapterID()}.Name(platform.Identifier[T]()).Version(defaultVersion)
}

// Name overrides the local name while retaining the namespace.
//
//	face := format.Define[Face](onebot).Name("face")
//
// Pass a name without the adapter prefix; Name adds it from the namespace.
//
// See [Declare message formats].
//
// [Declare message formats]: https://alonabot.github.io/en/docs/develop/adapter-messaging#declare-message-formats
func (d Definition[T]) Name(name string) Definition[T] {
	d.key.Name = d.namespace + "." + name
	return d
}

// Version overrides the default format version of 1.
//
//	face := format.Define[Face](onebot).Version(2)
//
// Use a nonzero version. The version contributes to format identity, so a
// decoder for one version does not accept a segment of another.
//
// See [Declare message formats].
//
// [Declare message formats]: https://alonabot.github.io/en/docs/develop/adapter-messaging#declare-message-formats
func (d Definition[T]) Version(version uint32) Definition[T] {
	d.key.Version = version
	return d
}

// Key returns the extension format name and version.
//
// See [Declare message formats].
//
// [Declare message formats]: https://alonabot.github.io/en/docs/develop/adapter-messaging#declare-message-formats
func (d Definition[T]) Key() message.FormatKey { return d.key }

// Description records usage information for discovery without changing the
// format's identity or schema. An empty text omits the description.
//
// See [Declare message formats].
//
// [Declare message formats]: https://alonabot.github.io/en/docs/develop/adapter-messaging#declare-message-formats
func (d Definition[T]) Description(text string) Definition[T] {
	d.description = text
	return d
}

// Example serializes a representative payload for format discovery.
//
//	receipt := format.Define[Receipt](shop).Example(Receipt{Count: 1})
//
// It captures the payload at the time of the call, so later edits to example
// do not alter it. If JSON encoding fails, [Definition.Descriptor] returns
// that error.
//
// See [Declare message formats].
//
// [Declare message formats]: https://alonabot.github.io/en/docs/develop/adapter-messaging#declare-message-formats
func (d Definition[T]) Example(example T) Definition[T] {
	d.example, d.exampleError = json.Marshal(example)
	if d.exampleError != nil {
		d.exampleError = fmt.Errorf("extension %q example: %w", d.key.Name, d.exampleError)
	}
	return d
}

// Export returns the format definition and its segment constructor.
//
//	receipt, segment := format.Define[Receipt](shop).Export()
//	part := segment(Receipt{Count: 1})
//
// Export returns a constructor bound to the definition's current name and
// version. Use the definition to register the format and the constructor to
// build matching segments.
//
// See [Declare message formats].
//
// [Declare message formats]: https://alonabot.github.io/en/docs/develop/adapter-messaging#declare-message-formats
func (d Definition[T]) Export() (Definition[T], func(T) message.Segment) {
	return d, d.Segment
}

// Descriptor describes the extension and derives its JSON schema.
//
//	format, err := receipt.Descriptor()
//
// The result retains the format identity, description, and a copy of any
// example even on error. Schema inference and example encoding errors can
// both be reported. A failed schema leaves SchemaJSON unset.
//
// See [Declare message formats].
//
// [Declare message formats]: https://alonabot.github.io/en/docs/develop/adapter-messaging#declare-message-formats
func (d Definition[T]) Descriptor() (format message.Format, err error) {
	format = message.Format{Name: d.key.Name, Version: d.key.Version, AdapterID: d.namespace, Status: message.SupportSupported, Description: d.description, ExampleJSON: bytes.Clone(d.example)}
	defer func() { err = errors.Join(err, d.exampleError) }()

	if reflect.TypeFor[T]().Kind() != reflect.Struct {
		return format, fmt.Errorf("extension %q payload must be a struct", d.key.Name)
	}

	schema, err := messagecodec.Schema[T]()
	if err != nil {
		return format, fmt.Errorf("extension %q schema: %w", d.key.Name, err)
	}
	raw, err := json.Marshal(schema)
	if err != nil {
		return format, fmt.Errorf("extension %q schema: %w", d.key.Name, err)
	}
	format.SchemaJSON = raw
	return format, nil
}

// Segment creates a segment with the declared format and encoded payload.
//
//	part := receipt.Segment(Receipt{Count: 1})
//
// An encoding error stays in the segment and is reported when the SDK serializes it for sending.
//
// See [Declare message formats].
//
// [Declare message formats]: https://alonabot.github.io/en/docs/develop/adapter-messaging#declare-message-formats
func (d Definition[T]) Segment(payload T) message.Segment {
	return native.Extension(d.namespace, d.key.Name, d.key.Version, payload)
}

// Decode reads the payload from a segment that matches this declaration.
//
//	order, err := receipt.Decode(part)
//
// A non-extension segment, or a mismatch in adapter ID, format name, or
// version, fails before decoding. Decode also returns errors recorded when
// the segment was constructed or encountered when decoding its JSON.
//
// See [Declare message formats].
//
// [Declare message formats]: https://alonabot.github.io/en/docs/develop/adapter-messaging#declare-message-formats
func (d Definition[T]) Decode(segment message.Segment) (T, error) {
	var value T
	extension, ok := segment.(message.ExtensionSegment)
	if !ok || extension.Name != d.key.Name || extension.Version != d.key.Version || extension.AdapterID != d.namespace {
		return value, fmt.Errorf("extension does not match %q version %d", d.key.Name, d.key.Version)
	}
	if err := messagecodec.Error(extension); err != nil {
		return value, err
	}

	if err := json.Unmarshal([]byte(extension.PayloadJSON), &value); err != nil {
		return value, fmt.Errorf("decode extension %q: %w", d.key.Name, err)
	}
	return value, nil
}
