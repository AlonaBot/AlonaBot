package message

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"

	"github.com/AlonaBot/AlonaBot/sdk/internal/messagecodec"
	"github.com/AlonaBot/AlonaBot/sdk/internal/platform"
)

const standardFormatVersion uint32 = 1

// FormatKey identifies a standard or extension format by name and version.
type FormatKey struct {
	Name    string
	Version uint32
}

// StandardFormat names a built-in segment format.
type StandardFormat string

const (
	// StandardText identifies text with optional rich-text entities.
	StandardText StandardFormat = "text"
	// StandardMarkdown identifies CommonMark text.
	StandardMarkdown StandardFormat = "markdown"
	// StandardMention identifies a user mention.
	StandardMention StandardFormat = "mention"
	// StandardImage identifies an image.
	StandardImage StandardFormat = "image"
	// StandardVideo identifies a video.
	StandardVideo StandardFormat = "video"
	// StandardVoice identifies a voice recording.
	StandardVoice StandardFormat = "voice"
	// StandardFile identifies a file.
	StandardFile StandardFormat = "file"
	// StandardQuote identifies a quoted message reference.
	StandardQuote StandardFormat = "quote"
	// StandardForward identifies a combined forward.
	StandardForward StandardFormat = "forward"
	// StandardButtons identifies attached button rows.
	StandardButtons StandardFormat = "buttons"
)

// Key returns the standard format name at version 1.
func (f StandardFormat) Key() FormatKey {
	return FormatKey{Name: string(f), Version: standardFormatVersion}
}

// Definition binds an adapter's format name and version to its Go payload type and optional display metadata.
type Definition[T any] struct {
	namespace    string
	key          FormatKey
	description  string
	example      json.RawMessage // JSON snapshot captured by Example.
	exampleError error           // Encoding failure from the latest Example call.
}

// Define declares a version 1 format in a platform namespace.
//
//	face := message.Define[Face](onebot)
//
// T must be a struct. The default local name is the type's snake_case name.
// See https://alonabot.github.io/en/docs/develop/adapter.
func Define[T any](ns interface{ AdapterID() string }) Definition[T] {
	return Definition[T]{namespace: ns.AdapterID()}.Name(platform.Identifier[T]()).Version(standardFormatVersion)
}

// Name sets the format's local name, without a platform prefix.
func (d Definition[T]) Name(name string) Definition[T] {
	d.key.Name = d.namespace + "." + name
	return d
}

// Version sets the format's explicitly declared protocol version.
func (d Definition[T]) Version(version uint32) Definition[T] {
	d.key.Version = version
	return d
}

// Key returns the extension format name and version.
func (d Definition[T]) Key() FormatKey { return d.key }

// Description annotates the format with usage information for discovery.
func (d Definition[T]) Description(text string) Definition[T] {
	d.description = text
	return d
}

// Example snapshots a typed payload for format discovery and validation.
func (d Definition[T]) Example(example T) Definition[T] {
	d.example, d.exampleError = json.Marshal(example)
	if d.exampleError != nil {
		d.exampleError = fmt.Errorf("extension %q example: %w", d.key.Name, d.exampleError)
	}
	return d
}

// Export returns the format definition and its segment constructor.
//
//	receipt, segment := message.Define[Receipt](shop).Export()
//	part := segment(Receipt{Count: 1})
func (d Definition[T]) Export() (Definition[T], func(T) Segment) {
	return d, d.Segment
}

// Descriptor describes the extension and derives its JSON schema.
//
//	format, err := receipt.Descriptor()
//
// The result retains the format identity, description and a copy of any example even on error. Schema inference and example encoding errors can both be reported.
func (d Definition[T]) Descriptor() (format MessageFormat, err error) {
	// 1. Copy display metadata for the result, including when schema inference fails.
	format = MessageFormat{Name: d.key.Name, Version: d.key.Version, AdapterID: d.namespace, Status: SupportSupported, Description: d.description, ExampleJSON: bytes.Clone(d.example)}
	defer func() { err = errors.Join(err, d.exampleError) }()

	// 2. Derive the schema from the Go payload type used to encode and decode segments.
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
func (d Definition[T]) Segment(payload T) Segment {
	return Extension(d.namespace, d.key.Name, d.key.Version, payload)
}

// Decode reads the payload from a segment that matches this declaration.
//
//	order, err := receipt.Decode(part)
//
// A mismatch in the adapter, format name or version returns an error. Encoding and JSON decoding errors are also returned.
func (d Definition[T]) Decode(segment Segment) (T, error) {
	// 1. Check the extension identity and any error saved when the segment was built.
	var value T
	extension, ok := segment.(ExtensionSegment)
	if !ok || extension.Name != d.key.Name || extension.Version != d.key.Version || extension.AdapterID != d.namespace {
		return value, fmt.Errorf("extension does not match %q version %d", d.key.Name, d.key.Version)
	}
	if err := messagecodec.Error(extension); err != nil {
		return value, err
	}

	// 2. Decode the matching payload into the declared Go type.
	if err := json.Unmarshal([]byte(extension.PayloadJSON), &value); err != nil {
		return value, fmt.Errorf("decode extension %q: %w", d.key.Name, err)
	}
	return value, nil
}
