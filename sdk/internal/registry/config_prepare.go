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

// PreparedConfig holds both forms of the settings for an account or plugin.
// JSON holds the whole document. Config reads only the fields in Schema.
// Do not change Schema after these views are built.
type PreparedConfig struct {
	// JSON includes keys outside the schema and may contain credentials.
	// Changing these bytes does not change Config.
	JSON []byte

	// Corrections lists changes made by the schema.
	// It does not list changes made by the loader.
	Corrections []configschema.Correction

	// Schema is nil for a standalone account with no schema file.
	// In that case Config has no fields.
	Schema *configschema.Schema
	Config Config
}

// PrepareConfig validates one JSON object and returns its effective snapshot.
//
// An empty schema declares no fields. If load is nil, skip the callback.
// Otherwise load receives a copy of the JSON. It must honor ctx.
// PrepareConfig may return on cancellation before load finishes.
// If the callback rejects the settings, return INVALID_ARGUMENT without
// sending the callback's error text to the host.
//
// When restart is true, the provided values must already be ready to use.
// If a loader change or a new default changes the values, return
// FAILED_PRECONDITION. Core has already prepared managed account settings.
// Do not return a view when preparation fails.
func PrepareConfig(ctx context.Context, load loader, schema []byte, raw []byte, restart bool) (PreparedConfig, error) {
	// 1. Check the input object and schema before calling the loader.
	// Keep the input document to compare with the result on restart.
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

	// 2. Let an optional loader propose changes on a copy of the input.
	// Continue only with a valid object returned before ctx ends.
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

	// 3. Apply the schema to get the effective settings.
	// On restart, reject any change from the original document, whether it
	// came from the loader or the schema.
	candidate, _ := json.Marshal(object)
	canonical, corrections, err := description.Correct(candidate)
	if err != nil {
		return PreparedConfig{}, err
	}
	if restart && !bytes.Equal(before, canonical) {
		return PreparedConfig{}, prepareError(pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, "config changed during restart")
	}

	// 4. Return the read-only view and corrections together.
	// Decode the accepted document first. Return neither if decoding fails
	// or ctx ends.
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

// PreparedValues builds a read-only view from raw using schema.
// Pass a non-nil schema and a JSON object that already passed validation.
// This call does not run the loader, add defaults or correct input.
//
// The result's JSON uses the bytes in raw. Config keeps a separate copy
// so later Profile overrides can start from the original settings.
// If decoding fails, return INVALID_ARGUMENT without sending the value.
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
