package registry

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"

	"github.com/AlonaBot/AlonaBot/contracts/configschema"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
)

type loader func(context.Context, json.RawMessage) (json.RawMessage, error)

// PreparedConfig pairs a complete account or plugin document with the
// read-only fields declared by its schema. Treat Schema as immutable.
// JSON can contain credentials and unknown fields that Config cannot read.
type PreparedConfig struct {
	// JSON includes undeclared keys and is separate from the view's private root bytes.
	JSON []byte

	// Corrections records schema rewrites made by PrepareConfig, not loader changes.
	Corrections []configschema.Correction

	// Schema is nil for a standalone account without a schema; Config then has no fields.
	Schema *configschema.Schema
	Config Config
}

// PrepareConfig validates one JSON object and returns its effective snapshot.
//
// An empty schema declares no fields. A nil load skips the plugin callback.
// A non-nil loader receives a private copy, and must honor ctx: cancellation
// can return before the loader exits. A loader rejection returns
// INVALID_ARGUMENT without forwarding the callback error to the host.
//
// With restart set, a change to the effective document, including an added
// default, fails with FAILED_PRECONDITION. Managed accounts use this because
// Core already chose the effective values. A failure returns no snapshot.
func PrepareConfig(ctx context.Context, load loader, schema []byte, raw []byte, restart bool) (PreparedConfig, error) {
	// 1. Validate the input and schema before starting any callback.
	// Keep the original values for comparison on restart.
	object, err := prepareObject(raw)
	if err != nil {
		return PreparedConfig{}, err
	}
	if len(schema) == 0 {
		schema = []byte(`{}`)
	}
	description, problems := configschema.Parse(schema)
	if len(problems) != 0 {
		return PreparedConfig{}, prepareError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "config schema is invalid at "+problems[0].Path+": "+problems[0].Message)
	}
	if err := ctx.Err(); err != nil {
		return PreparedConfig{}, prepareContextError(err)
	}

	before, _ := json.Marshal(object) // Objects decoded with UseNumber can be marshaled directly.

	// 2. Run the optional loader against a copy within the preparation deadline.
	if load != nil {
		type loadResult struct {
			raw json.RawMessage
			err error
		}
		loaded := make(chan loadResult, 1) // Buffered so the loader can finish after prepare returns.
		if err := ctx.Err(); err != nil {
			return PreparedConfig{}, prepareContextError(err)
		}
		go func() {
			result, err := load(ctx, bytes.Clone(before))
			loaded <- loadResult{result, err}
		}()
		select {
		case <-ctx.Done():
			return PreparedConfig{}, prepareContextError(ctx.Err())
		case result := <-loaded:
			if err := ctx.Err(); err != nil {
				return PreparedConfig{}, prepareContextError(err)
			}
			if result.err != nil {
				return PreparedConfig{}, prepareError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "config OnConfigLoad rejected the configuration")
			}
			transformed, err := prepareObject(result.raw)
			if err != nil {
				return PreparedConfig{}, err
			}
			object = transformed
		}
	}

	// 3. Apply schema corrections. On restart, reject both loader and schema changes.
	candidate, _ := json.Marshal(object)
	canonical, corrections, err := description.Correct(candidate)
	if err != nil {
		return PreparedConfig{}, err
	}
	if restart && !bytes.Equal(before, canonical) {
		return PreparedConfig{}, prepareError(pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, "config changed during restart")
	}

	// 4. Build the view only from accepted values. Do not return a
	// snapshot or emit warnings if the deadline elapsed during decoding.
	prepared, err := PreparedValues(description, canonical)
	if err != nil {
		return PreparedConfig{}, err
	}
	if err := ctx.Err(); err != nil {
		return PreparedConfig{}, prepareContextError(err)
	}
	WarnLegacyChatOptions(ctx, description, "", canonical)
	prepared.Corrections = corrections
	return prepared, nil
}

// PreparedValues builds a read-only view from a non-nil schema and an
// already validated JSON object. Callers must supply completed field values;
// this step does not run a loader, apply defaults or correct invalid input.
//
// The result's JSON aliases raw, but its view keeps a separate copy of the
// root for later profile overrides. A decoding failure returns INVALID_ARGUMENT
// without exposing the offending value to the host.
func PreparedValues(schema *configschema.Schema, raw []byte) (PreparedConfig, error) {
	source := &valueSource{schema: schema, raw: bytes.Clone(raw)}
	values, err := decodeValues(schema.Fields(), raw, nil, source)
	if err != nil {
		return PreparedConfig{}, prepareError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "config value decoding failed at $")
	}
	return PreparedConfig{JSON: raw, Schema: schema, Config: values}, nil
}

// prepareError builds a config validation error with a protocol code and safe message.
func prepareError(code pb.ErrorCode, message string) error {
	return &validate.Error{Code: code, Message: message}
}

// prepareContextError maps an ended context to a deadline or cancellation error.
func prepareContextError(err error) error {
	code := pb.ErrorCode_ERROR_CODE_CANCELLED
	if err == context.DeadlineExceeded {
		code = pb.ErrorCode_ERROR_CODE_DEADLINE_EXCEEDED
	}
	return prepareError(code, "config preparation context ended")
}

// prepareObject decodes a single JSON object and keeps raw values out of the error message.
func prepareObject(raw []byte) (map[string]any, error) {
	value, err := prepareJSON(raw)
	if err != nil {
		return nil, prepareError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "config is not valid JSON at $")
	}
	object, ok := value.(map[string]any)
	if !ok {
		return nil, prepareError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "config must be a JSON object at $")
	}
	return object, nil
}

// prepareJSON decodes one complete JSON value without rounding numbers.
func prepareJSON(raw []byte) (any, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return nil, fmt.Errorf("trailing JSON data")
	}
	return value, nil
}
