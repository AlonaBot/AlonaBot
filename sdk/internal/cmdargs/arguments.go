// Package cmdargs validates command handler signatures and derives wire
// command parameter descriptors from Go function and struct types.
package cmdargs

import (
	"fmt"
	"reflect"
	"strings"
	"time"
	"unicode"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

var (
	errorType   = reflect.TypeFor[error]()
	contentType = reflect.TypeFor[message.Content]()
)

// Types supplies the root SDK context and user ID types used to validate command callbacks.
type Types struct {
	CommandContext      reflect.Type
	ContinuationContext reflect.Type
	UserID              reflect.Type
}

// CheckHandler validates the callback signature and derives its reply mode, struct type and command parameters.
func CheckHandler(h any, continuation bool, types Types) (pb.HandlerMode, reflect.Type, []*pb.CommandParam, error) {
	expectedContext := types.CommandContext
	if continuation {
		expectedContext = types.ContinuationContext
	}
	t := reflect.TypeOf(h)
	if t == nil || t.Kind() != reflect.Func || reflect.ValueOf(h).IsNil() {
		return 0, nil, nil, fmt.Errorf("handler must be a non-nil function, got %T", h)
	}
	if t.IsVariadic() || t.NumIn() == 0 || t.In(0) != expectedContext {
		return 0, nil, nil, fmt.Errorf("handler's first parameter must be %s and it must not be variadic: %s", expectedContext, t)
	}

	// 1. Derive manual or automatic replies from the return signature before inspecting the parameters.
	var mode pb.HandlerMode
	switch {
	case t.NumOut() == 1 && t.Out(0) == errorType:
		mode = pb.HandlerMode_HANDLER_MODE_MANUAL
	case t.NumOut() == 2 && t.Out(0) == contentType && t.Out(1) == errorType:
		mode = pb.HandlerMode_HANDLER_MODE_AUTO_REPLY
	default:
		return 0, nil, nil, fmt.Errorf("handler may only return error or (message.Content, error): %s", t)
	}

	// 2. Use named struct fields or positional parameters. A struct must be the only parameter after the context.
	var params []*pb.CommandParam
	for i := 1; i < t.NumIn(); i++ {
		if t.In(i).Kind() == reflect.Struct {
			if t.NumIn() != 2 {
				return 0, nil, nil, fmt.Errorf("struct parameter %d must be the only parameter after %s", i, expectedContext)
			}
			params, err := structParameters(t.In(i), types.UserID)
			return mode, t.In(i), params, err
		}
		param, err := parameterType(t.In(i), types.UserID)
		if err != nil {
			return 0, nil, nil, fmt.Errorf("parameter %d: %w", i, err)
		}
		params = append(params, &pb.CommandParam{Name: fmt.Sprintf("arg%d", i), Type: param, Required: true})
	}
	return mode, nil, params, nil
}

// parameterType maps supported Go parameter types to wire types and rejects everything else.
func parameterType(t reflect.Type, userIDType reflect.Type) (pb.ParamType, error) {
	switch t {
	case userIDType:
		return pb.ParamType_PARAM_TYPE_USER, nil
	case reflect.TypeFor[*message.ImageSegment]():
		return pb.ParamType_PARAM_TYPE_IMAGE, nil
	case reflect.TypeFor[message.Chain]():
		return pb.ParamType_PARAM_TYPE_MESSAGE, nil
	case reflect.TypeFor[time.Duration]():
		return 0, fmt.Errorf("type %s is not supported", t)
	}
	switch t.Kind() {
	case reflect.String:
		return pb.ParamType_PARAM_TYPE_STRING, nil
	case reflect.Int, reflect.Int64:
		return pb.ParamType_PARAM_TYPE_INT, nil
	case reflect.Float64:
		return pb.ParamType_PARAM_TYPE_FLOAT, nil
	case reflect.Bool:
		return pb.ParamType_PARAM_TYPE_BOOL, nil
	default:
		return 0, fmt.Errorf("type %s is not supported (expected string, int64, int, float64, bool, sdk.UserID, *message.ImageSegment or message.Chain)", t)
	}
}

// structParameters builds parameters in field order and rejects invalid fields, tags and duplicate names.
func structParameters(t reflect.Type, userIDType reflect.Type) ([]*pb.CommandParam, error) {
	var params []*pb.CommandParam
	seen := make(map[string]bool, t.NumField())
	for i := 0; i < t.NumField(); i++ {
		field := t.Field(i)
		if !field.IsExported() || field.Anonymous {
			return nil, fmt.Errorf("field %s must be exported and not embedded", field.Name)
		}

		name, option, hasOption := strings.Cut(field.Tag.Get("arg"), ",")
		if hasOption && option != "raw" {
			return nil, fmt.Errorf("field %s has invalid arg option %q", field.Name, option)
		}
		if name == "" {
			name = argumentName(field.Name)
		}
		if seen[name] {
			return nil, fmt.Errorf("field %s has duplicate argument name %q", field.Name, name)
		}
		seen[name] = true

		typ := field.Type
		optional := typ.Kind() == reflect.Pointer && typ != reflect.TypeFor[*message.ImageSegment]()

		// Image parameters use pointers even in the wire type mapping. Other pointers represent an optional value.
		if optional {
			typ = typ.Elem()
		}
		paramType, err := parameterType(typ, userIDType)
		if err != nil {
			return nil, fmt.Errorf("field %s: %w", field.Name, err)
		}
		param := &pb.CommandParam{Name: name, Type: paramType, Required: !optional, Raw: hasOption}
		if value, ok := field.Tag.Lookup("default"); ok {
			if optional {
				return nil, fmt.Errorf("field %s cannot combine a pointer and a default", field.Name)
			}
			param.Required, param.DefaultValue = false, &value
		}
		params = append(params, param)
	}
	return params, nil
}

// argumentName lowercases the initial letter or initial acronym to derive the default parameter name.
func argumentName(name string) string {
	letters := []rune(name)
	end := 0
	for end < len(letters) && unicode.IsUpper(letters[end]) {
		end++
	}
	if end > 1 && end < len(letters) && unicode.IsLower(letters[end]) {
		end--
	}
	for i := 0; i < end; i++ {
		letters[i] = unicode.ToLower(letters[i])
	}
	return string(letters)
}
