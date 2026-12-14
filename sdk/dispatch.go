package sdk

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"runtime/debug"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"github.com/AlonaBot/AlonaBot/sdk/internal/convert"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
	"github.com/AlonaBot/AlonaBot/sdk/message"
	"google.golang.org/protobuf/proto"
)

// businessHandler dispatches Core requests through the frozen registration and binds callbacks to their subplugin.
func businessHandler(reg *registration) wire.Handler {
	// 1. Index routes and callback rules once for this Session.
	handlers := make(map[string]func(*invocation) error, len(reg.Events)+len(reg.Schedules))
	rules := make(map[string][]Rule, len(reg.Events))
	commands := make(map[string]command, len(reg.Commands))
	deferredRoutes := make(map[string]bool, len(reg.Events))
	functions := &continuationFunctions{functions: make(map[uint64]continuationFunction)}
	for _, route := range reg.Events {
		route := route
		handlers[route.RouteID] = func(c *invocation) error { return route.invoke(c, route.RouteID) }
		rules[route.RouteID] = route.rules
		deferredRoutes[route.RouteID] = route.continuation
	}

	// Tasks and events share manual handler execution. Cancellation does not release a handler that is still running.
	for _, job := range reg.Schedules {
		handlers[scheduleRoutePrefix+job.JobID] = func(c *invocation) error { return job.Handler(&TaskContext{c.messages()}) }
	}
	for _, task := range reg.tasks {
		handlers[taskRoutePrefix+task.Name] = func(c *invocation) error { return task.Invoke(&TaskContext{c.messages()}) }
	}

	for _, command := range reg.Commands {
		commands[commandRouteID(command)] = command
	}
	services := serviceHandler(reg)
	tools := toolHandler(reg)
	hooks := hookHandler(reg)

	// 2. Handle configuration and service calls before looking up command and event handlers.
	return func(ctx context.Context, in *wire.Inbound) wire.Response {
		switch in.Target {
		case wire.ServiceCommandAvailability:
			return commandAvailability(ctx, in, reg.plugin, commands)
		case wire.ServiceConfigPrepare, wire.ServiceConfigApply, wire.ServiceConfigDiscard, wire.ServiceConfigStatus:
			return reg.plugin.updateConfig(ctx, in)
		}
		if in.Target == wire.ServiceProfileSetOverrides {
			return reg.plugin.changeProfileOverrides(ctx, in)
		}

		ctx = context.WithValue(ctx, pluginContextKey{}, pluginScope{plugin: reg.plugin, subID: reg.subPlugins[in.Target]})
		if in.Target == wire.ServiceStreamDelta {
			return registry.ReceiveStream(ctx, in)
		}
		if response, ok := services(ctx, in); ok {
			return response
		}
		if response, ok := tools(ctx, in); ok {
			return response
		}
		if response, ok := hooks(ctx, in); ok {
			return response
		}

		// 3. Resolve the handler route and verify it matches the decoded request before invoking user code.
		handler, manualRoute := handlers[in.Target]
		command, commandRoute := commands[in.Target]
		if !manualRoute && !commandRoute {
			return dispatchError(pb.ErrorCode_ERROR_CODE_NOT_FOUND, "handler route not found")
		}

		request := &pb.HandlerRequest{}
		if err := decodeInvocation(in.Payload, request); err != nil {
			return dispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, err.Error())
		}
		if request.GetRouteId() != in.Target {
			return dispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "handler route_id does not match target")
		}

		if commandRoute {
			args, err := commandArguments(command, request.GetCommand(), request.GetEvent().GetTarget())
			if err != nil {
				return dispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, err.Error())
			}
			var groups []string
			if command.spec.GetMatch() == pb.CommandMatch_COMMAND_MATCH_REGEX {
				groups = request.GetCommand().GetRegexGroups()
			}
			return invokeHandler(ctx, in, request, command.mode == pb.HandlerMode_HANDLER_MODE_AUTO_REPLY, groups, command.rules, functions, command.continuation, func(c *invocation) (message.Content, error) {
				switch {
				case c.continuation:
					args[0] = reflect.ValueOf(c.continuationView())
					if command.spec.GetMatch() == pb.CommandMatch_COMMAND_MATCH_REGEX && len(args) == 2 {
						args[1] = reflect.ValueOf(groups)
					}
				case command.spec.GetMatch() == pb.CommandMatch_COMMAND_MATCH_PATH:
					args[0] = reflect.ValueOf(c.commandView())
				case command.spec.GetMatch() == pb.CommandMatch_COMMAND_MATCH_REGEX:
					args[0] = reflect.ValueOf(&RegexContext{c.handlerView()})
				default:
					args[0] = reflect.ValueOf(&MessageContext{c.handlerView()})
				}
				values := reflect.ValueOf(command.Handler).Call(args)
				var result message.Content
				if c.autoReply {
					if !values[0].IsNil() {
						result = values[0].Interface().(message.Content)
					}
				}
				if value := values[len(values)-1]; !value.IsNil() {
					return result, value.Interface().(error)
				}
				return result, nil
			})
		}
		return invokeHandler(ctx, in, request, false, nil, rules[in.Target], functions, deferredRoutes[in.Target], func(c *invocation) (message.Content, error) { return nil, handler(c) })
	}
}

// toolVisibility evaluates only the requested routes, preserving their order and subplugin scopes.
func toolVisibility(ctx context.Context, in *wire.Inbound, plugin *Plugin, routes map[string]toolRoute) (response wire.Response) {
	request := &pb.ToolVisibilityRequest{}
	if err := decodeInvocation(in.Payload, request); err != nil {
		return dispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, err.Error())
	}
	defer func() {
		if p := recover(); p != nil {
			slog.Error("tool visibility callback panicked", "panic", fmt.Sprint(p), "stack", string(debug.Stack()))
			response = dispatchError(pb.ErrorCode_ERROR_CODE_INTERNAL, "tool visibility callback panicked")
		}
	}()

	result := &pb.ToolVisibilityResponse{}
	for _, id := range request.GetRouteIds() {
		if err := ctx.Err(); err != nil {
			code := pb.ErrorCode_ERROR_CODE_CANCELLED
			if errors.Is(err, context.DeadlineExceeded) {
				code = pb.ErrorCode_ERROR_CODE_DEADLINE_EXCEEDED
			}
			return dispatchError(code, err.Error())
		}

		route := routes[id]
		if route.visibleWhen == nil {
			return dispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, fmt.Sprintf("route %q has no visibility callback", id))
		}
		scope := context.WithValue(ctx, pluginContextKey{}, pluginScope{plugin: plugin, subID: route.SubID})
		visible, err := func() (bool, error) {
			c, finish := rpcInvocation(scope, in, plugin, route.SubID, request.GetContext())
			defer finish()
			return route.visibleWhen(&VisibilityContext{serviceView{callContext{c}, sessionView{c}}})
		}()
		if err != nil {
			var public *Error
			if errors.As(err, &public) {
				return dispatchError(pb.ErrorCode(public.Code), public.Message)
			}
			slog.Error("tool visibility check failed", "route_id", id, "error", err)
			return dispatchError(pb.ErrorCode_ERROR_CODE_INTERNAL, "tool visibility check failed")
		}
		result.AlwaysVisible = append(result.AlwaysVisible, visible)
	}
	payload, err := registry.EncodeProtoPayload(result)
	if err != nil {
		return dispatchError(pb.ErrorCode_ERROR_CODE_INTERNAL, err.Error())
	}
	return wire.Response{Payload: payload}
}

// commandAvailability evaluates only the requested routes, preserving their order and subplugin scopes.
func commandAvailability(ctx context.Context, in *wire.Inbound, plugin *Plugin, commands map[string]command) (response wire.Response) {
	request := &pb.CommandAvailabilityRequest{}
	if err := decodeInvocation(in.Payload, request); err != nil {
		return dispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, err.Error())
	}
	defer func() {
		if p := recover(); p != nil {
			slog.Error("command availability callback panicked", "panic", fmt.Sprint(p), "stack", string(debug.Stack()))
			response = dispatchError(pb.ErrorCode_ERROR_CODE_INTERNAL, "command availability callback panicked")
		}
	}()

	result := &pb.CommandAvailabilityResponse{}
	for _, id := range request.GetRouteIds() {
		if err := ctx.Err(); err != nil {
			code := pb.ErrorCode_ERROR_CODE_CANCELLED
			if errors.Is(err, context.DeadlineExceeded) {
				code = pb.ErrorCode_ERROR_CODE_DEADLINE_EXCEEDED
			}
			return dispatchError(code, err.Error())
		}

		route := commands[id]
		if route.availableWhen == nil {
			return dispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, fmt.Sprintf("route %q has no availability callback", id))
		}
		scope := context.WithValue(ctx, pluginContextKey{}, pluginScope{plugin: plugin, subID: route.subID})
		available, err := func() (bool, error) {
			c, finish := rpcInvocation(scope, in, plugin, route.subID, request.GetContext())
			defer finish()
			return route.availableWhen(&AvailabilityContext{serviceView{callContext{c}, sessionView{c}}})
		}()
		if err != nil {
			var public *Error
			if errors.As(err, &public) {
				return dispatchError(pb.ErrorCode(public.Code), public.Message)
			}
			slog.Error("command availability check failed", "route_id", id, "error", err)
			return dispatchError(pb.ErrorCode_ERROR_CODE_INTERNAL, "command availability check failed")
		}
		result.Available = append(result.Available, available)
	}
	payload, err := registry.EncodeProtoPayload(result)
	if err != nil {
		return dispatchError(pb.ErrorCode_ERROR_CODE_INTERNAL, err.Error())
	}
	return wire.Response{Payload: payload}
}

// invokeHandler runs route rules and a handler or continuation and preserves the propagation decision on error.
func invokeHandler(ctx context.Context, in *wire.Inbound, request *pb.HandlerRequest, autoReply bool, groups []string, rules []Rule, functions *continuationFunctions, deferred bool, handler func(*invocation) (message.Content, error)) (response wire.Response) {
	// 1. Create the invocation lifetime. End it when the callback returns or panics so child work can stop.
	parentContext := ctx
	ctx, cancel := context.WithCancel(ctx)
	event := request.GetEvent()
	scope, _ := ctx.Value(pluginContextKey{}).(pluginScope)
	c := &invocation{plugin: scope.plugin, subID: scope.subID, ctx: ctx, inbound: in, event: event, autoReply: autoReply, match: groups, continuations: functions, continuation: request.ContinuationOf != nil, commandConsumed: request.GetContext().GetCommandConsumed(), chatType: request.GetContext().GetChatType()}
	c.freezeProfile(request.GetContext())
	bindServiceContext(c)
	outcome := &pb.HandlerOutcome{Propagation: pb.Propagation_PROPAGATION_CONTINUE}
	c.active.Store(true)

	finish := func() {
		// Hold the propagation lock while ending the call and taking its final stop decision.
		c.propagationMu.Lock()
		c.active.Store(false)
		if c.stopped && !deferred && !c.continuation {
			outcome.Propagation = pb.Propagation_PROPAGATION_STOP
		}
		c.propagationMu.Unlock()
		cancel()
	}

	defer func() {
		finish()
		if p := recover(); p != nil {
			c.Logger().Error("handler panic", "panic", fmt.Sprint(p), "stack", string(debug.Stack()))
			response.Err = &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_INTERNAL, SafeMessage: "handler panicked"}
			outcome.Chain = nil
		}

		// Preserve a propagation stop even when the handler returned an error.
		payload, err := registry.EncodeProtoPayload(outcome)
		if err != nil {
			response.Err = &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_INTERNAL, SafeMessage: "encode HandlerOutcome: " + err.Error()}
			// Return the propagation result on its own if the reply chain cannot be encoded.
			outcome.Chain = nil
			payload, err = registry.EncodeProtoPayload(outcome)
			if err != nil {
				response = dispatchError(pb.ErrorCode_ERROR_CODE_INTERNAL, "encode propagation outcome: "+err.Error())
				return
			}
		}
		response.Payload = payload

		if response.Err != nil || parentContext.Err() != nil {
			c.discardContinuation()
		}
	}()

	// 2. Apply the same lifetime and error handling to rules and callbacks. Mark a match only after the rules accept it.
	var chain message.Content
	var err error
	matched := true
	if c.continuation {
		rules = nil // the original invocation already ran the rules
		if !deferred {
			functions.mu.Lock()
			fn, ok := functions.functions[request.GetContinuationOf()]
			if ok && fn.routeID == in.Target {
				delete(functions.functions, request.GetContinuationOf())
			}
			functions.mu.Unlock()
			if !ok || fn.routeID != in.Target {
				return dispatchError(pb.ErrorCode_ERROR_CODE_NOT_FOUND, "continuation function not found")
			}
			handler = func(c *invocation) (message.Content, error) { return nil, fn.fn(c.continuationView()) }
		}
	}

	for _, rule := range rules {
		matched, err = rule(&RuleContext{callContext{c}, sessionView{c}, eventView{c}, incomingText{c}})
		if err != nil || !matched {
			break
		}
	}

	if matched && err == nil {
		outcome.Matched = true
		c.inHandler = true
		if deferred && !c.continuation {
			err = c.callContinuation(wire.ServiceContinuationStart, &pb.ContinuationStartRequest{}, &pb.ContinuationStartResponse{})
		} else {
			chain, err = handler(c)
		}
	}

	// 3. Send a continuation reply before its parent call expires. Core sends automatic replies from original handlers.
	if err == nil && c.continuation && autoReply && len(convert.ContentChain(chain)) != 0 {
		_, err = c.send(chain, registry.SendOptions{ReplyConfig: true})
		chain = nil // the continuation has already sent this reply
	}
	finish()
	if err != nil {
		var public *Error
		if errors.As(err, &public) {
			response.Err = &pb.ErrorInfo{Code: pb.ErrorCode(public.Code), SafeMessage: public.Message}
		} else {
			c.Logger().Error("handler returned an error", "error", err)
			response.Err = &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_INTERNAL, SafeMessage: "handler returned an error"}
		}
	}
	if err == nil && autoReply && len(convert.ContentChain(chain)) != 0 {
		encoded, err := convert.ContentToProto(chain, event.GetTarget())
		if err != nil {
			var failure *Error
			if !errors.As(err, &failure) {
				panic(err) // recover conversion failures at the handler boundary when there is no SDK error
			}
			response.Err = convert.ErrorToProto(failure)
		} else {
			outcome.Chain = encoded
		}
	}

	return response
}

// Match returns the full regex match followed by its capture groups, or nil for a non-regex route.
func (c *invocation) Match() []string { return c.match }

// commandArguments decodes wire arguments into the registered handler types and returns the first error.
func commandArguments(command command, invocation *pb.CommandInvocation, target *pb.Target) ([]reflect.Value, error) {
	// 1. Check that the invocation matches the registered parameter count.
	params := command.spec.GetParams()
	if invocation == nil || len(invocation.GetArgs()) != len(params) {
		return nil, errors.New("command arguments or handler do not match the registered signature")
	}

	// 2. Bind Core-parsed values to the positional arguments or struct fields.
	handlerType := reflect.TypeOf(command.Handler)
	args := make([]reflect.Value, handlerType.NumIn())
	if command.structure != nil {
		args[1] = reflect.New(command.structure).Elem()
	}
	for i, param := range params {
		arg := invocation.Args[i]
		if arg.GetName() != param.GetName() {
			return nil, fmt.Errorf("parameter %q does not match the registered name or type", param.GetName())
		}
		var typ reflect.Type
		if command.structure != nil {
			typ = command.structure.Field(i).Type
		} else {
			typ = handlerType.In(i + 1)
		}

		value, err := commandArgument(arg, param, typ, target)
		if err != nil {
			return nil, err
		}
		if command.structure != nil {
			args[1].Field(i).Set(value)
		} else {
			args[i+1] = value
		}
	}
	return args, nil
}

// commandArgument converts a parsed argument to the callback's Go type. An absent optional value yields the zero value.
func commandArgument(arg *pb.ArgValue, param *pb.CommandParam, typ reflect.Type, target *pb.Target) (reflect.Value, error) {
	if arg.GetValue() == nil {
		if param.GetRequired() || param.DefaultValue != nil {
			return reflect.Value{}, fmt.Errorf("parameter %q is missing a value", param.GetName())
		}
		return reflect.Zero(typ), nil
	}

	var value reflect.Value
	var paramType pb.ParamType
	switch v := arg.GetValue().(type) {
	case *pb.ArgValue_StringValue:
		value, paramType = reflect.ValueOf(v.StringValue), pb.ParamType_PARAM_TYPE_STRING
	case *pb.ArgValue_IntValue:
		value, paramType = reflect.ValueOf(v.IntValue), pb.ParamType_PARAM_TYPE_INT
	case *pb.ArgValue_FloatValue:
		value, paramType = reflect.ValueOf(v.FloatValue), pb.ParamType_PARAM_TYPE_FLOAT
	case *pb.ArgValue_BoolValue:
		value, paramType = reflect.ValueOf(v.BoolValue), pb.ParamType_PARAM_TYPE_BOOL
	case *pb.ArgValue_UserId:
		value, paramType = reflect.ValueOf(UserID(v.UserId)), pb.ParamType_PARAM_TYPE_USER
	case *pb.ArgValue_Image:
		value, paramType = reflect.ValueOf(convert.ImageFromProto(v.Image)), pb.ParamType_PARAM_TYPE_IMAGE
	case *pb.ArgValue_Message:
		value, paramType = reflect.ValueOf(convert.ChainFromProto(v.Message, target)), pb.ParamType_PARAM_TYPE_MESSAGE
	}
	if paramType != param.GetType() {
		return reflect.Value{}, fmt.Errorf("parameter %q value has an incorrect type", param.GetName())
	}

	if typ.Kind() == reflect.Pointer && value.Type() != typ {
		pointer := reflect.New(typ.Elem())
		pointer.Elem().Set(value.Convert(typ.Elem()))
		return pointer.Convert(typ), nil
	}
	return value.Convert(typ), nil
}

// decodeInvocation checks the encoding, schema ID and version before decoding into message.
func decodeInvocation(payload wire.Payload, message proto.Message) error {
	if payload.Encoding != pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF || payload.SchemaID != validate.SchemaID(message) || payload.SchemaVersion != registry.SchemaVersion {
		return fmt.Errorf("expected %s protobuf schema version %d", message.ProtoReflect().Descriptor().Name(), registry.SchemaVersion)
	}

	if err := proto.Unmarshal(payload.Bytes, message); err != nil {
		return fmt.Errorf("decode %s: %w", message.ProtoReflect().Descriptor().Name(), err)
	}
	return nil
}

// dispatchError returns a payload-free response with the given code and safe message.
func dispatchError(code pb.ErrorCode, message string) wire.Response {
	return wire.Response{Err: &pb.ErrorInfo{Code: code, SafeMessage: message}}
}
