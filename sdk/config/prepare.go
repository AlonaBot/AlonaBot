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

// init binds configuration preparation and deferred subplugin reads to the SDK.
func init() {
	registry.PrepareConfig = func(ctx context.Context, load func(context.Context, json.RawMessage) (json.RawMessage, error), schema, raw []byte, restart bool, target any) error {
		result, err := prepare(ctx, load, schema, raw, restart)
		*target.(*prepared) = result
		return err
	}
	registry.BindConfig = func(target, resolve any) { target.(*Config).resolve = resolve.(func() Config) }
}

type loader func(context.Context, json.RawMessage) (json.RawMessage, error)
type prepared = registry.PreparedConfig[Config]

// prepare validates, transforms and corrects a candidate, rejecting changes on restart.
func prepare(ctx context.Context, load loader, schema []byte, raw []byte, restart bool) (prepared, error) {
	object, err := prepareObject(raw)
	if err != nil {
		return prepared{}, err
	}
	if len(schema) == 0 {
		schema = []byte(`{}`)
	}
	description, problems := configschema.Parse(schema)
	if len(problems) != 0 {
		return prepared{}, prepareError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "config schema is invalid at "+problems[0].Path+": "+problems[0].Message)
	}
	if err := ctx.Err(); err != nil {
		return prepared{}, prepareContextError(err)
	}

	before, _ := json.Marshal(object) // Objects decoded with UseNumber can be marshaled directly.

	// 1. Let the loader transform a copy of the original object within the preparation deadline.
	if load != nil {
		type loadResult struct {
			raw json.RawMessage
			err error
		}
		loaded := make(chan loadResult, 1) // Buffered so the loader can finish after prepare returns.
		if err := ctx.Err(); err != nil {
			return prepared{}, prepareContextError(err)
		}
		go func() {
			result, err := load(ctx, bytes.Clone(before))
			loaded <- loadResult{result, err}
		}()
		select {
		case <-ctx.Done():
			return prepared{}, prepareContextError(ctx.Err())
		case result := <-loaded:
			if err := ctx.Err(); err != nil {
				return prepared{}, prepareContextError(err)
			}
			if result.err != nil {
				return prepared{}, prepareError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "config OnConfigLoad rejected the configuration")
			}
			transformed, err := prepareObject(result.raw)
			if err != nil {
				return prepared{}, err
			}
			object = transformed
		}
	}

	// 2. Apply schema corrections and compare the full result on restart, including any loader changes.
	candidate, _ := json.Marshal(object)
	canonical, corrections, err := description.Correct(candidate)
	if err != nil {
		return prepared{}, err
	}
	if restart && !bytes.Equal(before, canonical) {
		return prepared{}, prepareError(pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, "config changed during restart")
	}
	source := &valueSource{schema: description, raw: bytes.Clone(canonical)}
	values, err := decodeValues(description.Fields(), canonical, nil, source)
	if err != nil {
		return prepared{}, prepareError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "config value decoding failed at $")
	}
	if err := ctx.Err(); err != nil {
		return prepared{}, prepareContextError(err)
	}
	registry.WarnLegacyChatOptions(ctx, description, "", canonical)
	return prepared{JSON: canonical, Corrections: corrections, Schema: description, Config: values}, nil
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
