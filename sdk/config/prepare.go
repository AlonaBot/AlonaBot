package config

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"

	"github.com/AlonaBot/AlonaBot/contracts/configschema"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
)

// Loader returns the full JSON object to use before defaults and corrections
// are applied. Keep it free of side effects and stop work when ctx ends.
type Loader func(ctx context.Context, raw json.RawMessage) (json.RawMessage, error)

// Prepared holds the canonical candidate configuration, its corrections and a typed read-only view.
type Prepared struct {
	JSON        []byte // Canonical JSON, including unknown keys from the object handed to the schema.
	Corrections []configschema.Correction
	Values      Values
}

// Prepare validates a raw JSON object against schema and returns its canonical form and typed values.
//
//	prepared, err := config.Prepare(ctx, nil, []byte(`{"limit":{"type":"int","default":10}}`), []byte(`{}`), false)
//
// load may replace the entire object. Pass nil to apply the schema directly
// to the original object. Schema correction preserves unknown keys in its input.
// An empty schema declares no fields. When restart is true, the canonical
// result must match the original object or Prepare returns a [validate.Error]
// with code FAILED_PRECONDITION. An invalid object or schema returns
// INVALID_ARGUMENT.
//
// When Prepare detects that ctx has ended, it stops waiting for load and
// discards its result. It returns a [validate.Error] with code CANCELLED on
// cancellation or DEADLINE_EXCEEDED when the deadline expires.
func Prepare(ctx context.Context, load Loader, schema []byte, raw []byte, restart bool) (Prepared, error) {
	object, err := prepareObject(raw)
	if err != nil {
		return Prepared{}, err
	}
	if len(schema) == 0 {
		schema = []byte(`{}`)
	}
	description, problems := configschema.Parse(schema)
	if len(problems) != 0 {
		return Prepared{}, prepareError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "config schema is invalid at "+problems[0].Path+": "+problems[0].Message)
	}
	if err := ctx.Err(); err != nil {
		return Prepared{}, prepareContextError(err)
	}

	before, _ := json.Marshal(object) // Objects decoded with UseNumber can be marshaled directly.

	// 1. Let the loader transform a copy of the original object within the preparation deadline.
	if load != nil {
		type loadResult struct {
			raw json.RawMessage
			err error
		}
		loaded := make(chan loadResult, 1) // Buffered so the loader can finish after Prepare returns.
		if err := ctx.Err(); err != nil {
			return Prepared{}, prepareContextError(err)
		}
		go func() {
			result, err := load(ctx, bytes.Clone(before))
			loaded <- loadResult{result, err}
		}()
		select {
		case <-ctx.Done():
			return Prepared{}, prepareContextError(ctx.Err())
		case result := <-loaded:
			if err := ctx.Err(); err != nil {
				return Prepared{}, prepareContextError(err)
			}
			if result.err != nil {
				return Prepared{}, prepareError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "config OnConfigLoad rejected the configuration")
			}
			transformed, err := prepareObject(result.raw)
			if err != nil {
				return Prepared{}, err
			}
			object = transformed
		}
	}

	// 2. Apply schema corrections and compare the full result on restart, including any loader changes.
	candidate, _ := json.Marshal(object)
	canonical, corrections, err := description.Correct(candidate)
	if err != nil {
		return Prepared{}, err
	}
	if restart && !bytes.Equal(before, canonical) {
		return Prepared{}, prepareError(pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, "config changed during restart")
	}
	values, err := newValues(schema, canonical)
	if err != nil {
		return Prepared{}, prepareError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "config value decoding failed at $")
	}
	if err := ctx.Err(); err != nil {
		return Prepared{}, prepareContextError(err)
	}
	registry.WarnLegacyChatOptions(ctx, description, "", canonical)
	return Prepared{JSON: canonical, Corrections: corrections, Values: values}, nil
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
