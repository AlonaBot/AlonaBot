package message

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"

	"github.com/AlonaBot/AlonaBot/sdk/internal/messagecodec"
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

// ExtensionDefinition binds an adapter's format name and version to its Go payload type and optional display metadata.
type ExtensionDefinition[T any] struct {
	key          FormatKey
	description  string
	example      json.RawMessage // JSON snapshot captured by Describe.
	exampleError error           // Encoding failure from the latest Describe call.
}

// ExtensionFormat declares a platform-prefixed message format and its schema version.
//
//	receipt := message.ExtensionFormat[Receipt]("shop.receipt", 1)
//
// T must be a struct. Use the adapter ID as the prefix of name and a nonzero
// schema version. The registry validates the declaration before startup.
func ExtensionFormat[T any](name string, version uint32) ExtensionDefinition[T] {
	return ExtensionDefinition[T]{key: FormatKey{Name: name, Version: version}}
}

// Key returns the extension format name and version.
func (d ExtensionDefinition[T]) Key() FormatKey { return d.key }

// Describe returns a copy with a description and a JSON snapshot of example.
//
//	receipt = receipt.Describe("A completed order.", Receipt{Count: 1})
//
// Later edits to example do not change the snapshot. Each call replaces the previous metadata and encoding error. [ExtensionDefinition.Descriptor] and adapter registration report that error.
func (d ExtensionDefinition[T]) Describe(description string, example T) ExtensionDefinition[T] {
	d.description = description
	d.example, d.exampleError = json.Marshal(example)
	if d.exampleError != nil {
		d.exampleError = fmt.Errorf("extension %q example: %w", d.key.Name, d.exampleError)
	}
	return d
}

// Descriptor describes the extension and derives its JSON schema.
//
//	format, err := receipt.Descriptor()
//
// The result retains the format identity, description and a copy of any example even on error. Schema inference and example encoding errors can both be reported.
func (d ExtensionDefinition[T]) Descriptor() (format MessageFormat, err error) {
	// 1. Copy display metadata for the result, including when schema inference fails.
	format = MessageFormat{Name: d.key.Name, Version: d.key.Version, AdapterID: d.adapterID(), Status: SupportSupported, Description: d.description, ExampleJSON: bytes.Clone(d.example)}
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

// adapterID returns the prefix before the final dot, or an empty string when the name has no dot.
func (d ExtensionDefinition[T]) adapterID() string {
	index := strings.LastIndexByte(d.key.Name, '.')
	if index < 0 {
		return ""
	}
	return d.key.Name[:index]
}

// Segment creates a segment with the declared format and encoded payload.
//
//	part := receipt.Segment(Receipt{Count: 1})
//
// An encoding error stays in the segment and is reported when the SDK serializes it for sending.
func (d ExtensionDefinition[T]) Segment(payload T) Segment {
	return Extension(d.adapterID(), d.key.Name, d.key.Version, payload)
}

// Decode reads the payload from a segment that matches this declaration.
//
//	order, err := receipt.Decode(part)
//
// A mismatch in the adapter, format name or version returns an error. Encoding and JSON decoding errors are also returned.
func (d ExtensionDefinition[T]) Decode(segment Segment) (T, error) {
	// 1. Check the extension identity and any error saved when the segment was built.
	var value T
	extension, ok := segment.(ExtensionSegment)
	if !ok || extension.Name != d.key.Name || extension.Version != d.key.Version || extension.AdapterID != d.adapterID() {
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
