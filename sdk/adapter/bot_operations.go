package adapter

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/AlonaBot/AlonaBot/contracts/debugapi"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/internal/convert"
	"github.com/google/jsonschema-go/jsonschema"
	"google.golang.org/protobuf/encoding/protojson"
)

type botOperation struct {
	debugapi.Operation
	params *jsonschema.Resolved
	result *jsonschema.Resolved
}

// botOperations compiles the adapter's typed platform actions for discovery and invocation.
func botOperations(actions []ActionDeclaration) ([]botOperation, error) {
	descriptor, err := convert.DescriptorToProto(&convert.Descriptor{Actions: actions})
	if err != nil {
		return nil, err
	}

	operations := make([]botOperation, 0, len(descriptor.Actions))
	for _, action := range descriptor.Actions {
		operation := botOperation{Operation: debugapi.Operation{
			Name: action.Name, Version: action.Version,
			Scope:        debugapi.ActionScope(strings.TrimPrefix(action.Scope.String(), "ACTION_SCOPE_")),
			ParamsSchema: json.RawMessage(action.ParamsSchemaJson),
			ResultSchema: json.RawMessage(action.ResultSchemaJson),
		}}
		operation.params, err = compileBotActionSchema(operation.ParamsSchema)
		if err != nil {
			return nil, fmt.Errorf("compile parameters for action %q: %w", action.Name, err)
		}
		operation.result, err = compileBotActionSchema(operation.ResultSchema)
		if err != nil {
			return nil, fmt.Errorf("compile result for action %q: %w", action.Name, err)
		}
		operations = append(operations, operation)
	}
	return operations, nil
}

// compileBotActionSchema prepares the declared JSON schema for reuse by all HTTP calls.
func compileBotActionSchema(raw json.RawMessage) (*jsonschema.Resolved, error) {
	var schema jsonschema.Schema
	if err := json.Unmarshal(raw, &schema); err != nil {
		return nil, err
	}
	return schema.Resolve(nil)
}

// httpOperations returns the public operation declarations in adapter registration order.
func (b *Bot) httpOperations(w http.ResponseWriter, _ *http.Request) {
	operations := make([]debugapi.Operation, len(b.operations))
	for index, operation := range b.operations {
		operations[index] = operation.Operation
	}
	writeBotJSON(w, http.StatusOK, operations)
}

// httpCall verifies the declared scope and schema before invoking the bound platform action.
func (b *Bot) httpCall(w http.ResponseWriter, r *http.Request) {
	request, err := b.readCall(r)
	if err != nil {
		writeBotJSON(w, http.StatusBadRequest, debugapi.Result{Error: debugError(err, nil)})
		return
	}

	index := slices.IndexFunc(b.operations, func(operation botOperation) bool {
		return operation.Name == request.Name && operation.Version == request.Version
	})
	if index < 0 {
		writeBotJSON(w, http.StatusBadRequest, debugapi.Result{Error: debugError(errcode.InvalidArgument.New("operation name or version is not available"), nil)})
		return
	}
	operation := b.operations[index]
	if (operation.Scope == debugapi.ScopeChat) != (request.To != "") {
		writeBotJSON(w, http.StatusBadRequest, debugapi.Result{Error: debugError(errcode.InvalidArgument.New("operation target does not match its declared scope"), nil)})
		return
	}
	if err := checkActionJSON(request.Params, operation.params); err != nil {
		writeBotJSON(w, http.StatusBadRequest, debugapi.Result{Error: debugError(errcode.InvalidArgument.Errorf("invalid action parameters: %v", err), nil)})
		return
	}

	// Preserve a partial payload if the adapter also reports a platform error.
	trace := make([]byte, botIdentifierBytes)
	rand.Read(trace)
	result := debugapi.Result{TraceID: hex.EncodeToString(trace)}
	raw, safe := b.binding.Action(b.instance, r.Context(), request.To, request.Name, request.Version, request.Params)
	if len(raw) != 0 || safe == nil {
		if err := checkActionJSON(raw, operation.result); err != nil {
			failure := errcode.Internal.Errorf("invalid adapter action result: %v", err)
			if safe != nil {
				failure.Message += "; " + safe.Error()
			}
			result.Error = debugError(failure, trace)
			writeBotJSON(w, http.StatusOK, result)
			return
		}
		result.Payload = raw
	}
	if safe != nil {
		result.Error = debugError(safe, trace)
	}
	writeBotJSON(w, http.StatusOK, result)
}

// readCall decodes a debug call and binds its one explicit target to this bot.
func (b *Bot) readCall(r *http.Request) (debugapi.Call, error) {
	var request struct {
		debugapi.Call
		Instance json.RawMessage `json:"instance"`
		To       json.RawMessage `json:"to"`
	}
	if err := decodeBotJSON(r.Body, &request); err != nil {
		return debugapi.Call{}, errcode.InvalidArgument.New(err.Error())
	}
	if (request.Instance == nil) == (request.To == nil) {
		return debugapi.Call{}, errcode.InvalidArgument.New("provide either instance for an account operation or to for a chat operation")
	}
	if request.To != nil {
		if err := json.Unmarshal(request.To, &request.Call.To); err != nil {
			return debugapi.Call{}, errcode.InvalidArgument.New(err.Error())
		}
		target, err := b.chatTarget(request.Call.To)
		if err != nil {
			return debugapi.Call{}, err
		}
		request.Call.To = convert.SessionFromProto(target)
	} else {
		if err := json.Unmarshal(request.Instance, &request.Call.Instance); err != nil {
			return debugapi.Call{}, errcode.InvalidArgument.New(err.Error())
		}
		if request.Call.Instance != b.instanceID {
			return debugapi.Call{}, errcode.InvalidArgument.Errorf("target does not match bot instance %q", b.instanceID)
		}
	}
	return request.Call, nil
}

// checkActionJSON verifies the entire original JSON value using the declared action schema.
func checkActionJSON(raw json.RawMessage, schema *jsonschema.Resolved) error {
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		return err
	}
	return schema.Validate(value)
}

// debugError preserves the business error code, message and protobuf JSON details.
func debugError(err error, trace []byte) *debugapi.Error {
	if err == nil {
		return nil
	}

	code := errcode.Of(err)
	if code == 0 {
		code = errcode.Internal
	}
	var public *errcode.Error
	message := err.Error()
	if errors.As(err, &public) {
		message = public.Message
	}
	detail := &pb.ErrorInfo{Code: pb.ErrorCode(code), SafeMessage: message, TraceId: trace}
	return &debugapi.Error{
		Code: strings.TrimPrefix(code.String(), "ERROR_CODE_"), Message: message,
		Details: json.RawMessage(protojson.Format(detail)),
	}
}
