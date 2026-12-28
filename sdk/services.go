package sdk

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"slices"
	"strings"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
	"google.golang.org/protobuf/proto"
)

// collectServices rebuilds the service descriptors using the bound schemas and stores them in reg.services with aggregate validation.
func collectServices(root *Plugin, reg *registration) error {
	// 1. Reset the collected state and load the bound schemas.
	r := &root.services
	r.Schemas = root.binding.Resources.ServiceSchemas
	r.Services = nil
	r.Errs = nil

	// 2. Resolve only unique, complete declarations into service routes.
	seen := make(map[string]bool)
	for _, b := range r.Builders {
		component, name, ok := strings.Cut(b.Target, "/")
		_, componentError := validate.PluginID(component)
		invalidDeclaration := !ok || !validate.IsServiceName(name) || component != "@agent" && componentError != nil
		if b.Target == "" && b.Name != "" { // a local service can leave its component ID to registration
			invalidDeclaration = !validate.IsServiceName(b.Name)
		}
		if invalidDeclaration || b.Encoding == pb.PayloadEncoding_PAYLOAD_ENCODING_UNSPECIFIED {
			switch {
			case b.SupportsID && b.IDSet && b.Name == "":
				r.Errs = append(r.Errs, fmt.Errorf("agent hook %q has an empty ID", b.Stage))
			case b.SupportsID:
				r.Errs = append(r.Errs, fmt.Errorf("agent hook %q has an invalid service name %q", b.Stage, b.Name))
			default:
				r.Errs = append(r.Errs, fmt.Errorf("service %q has an invalid declaration", b.Target))
			}
			continue
		}
		if seen[b.Name] {
			if b.SupportsID {
				r.Errs = append(r.Errs, fmt.Errorf("service %q registered twice; use .ID to distinguish routes", b.Name))
			} else {
				r.Errs = append(r.Errs, fmt.Errorf("service %q registered twice", b.Name))
			}
			continue
		}
		seen[b.Name] = true
		if b.Handles != 1 || b.AfterHandle {
			r.Errs = append(r.Errs, fmt.Errorf("service %q has invalid Handle sequence", b.Target))
			continue
		}
		route, err := b.Prepare()
		if err != nil {
			target := b.Target
			if target == "" {
				target = "/" + b.Name
			}
			r.Errs = append(r.Errs, fmt.Errorf("service %q: %w", target, err))
			continue
		}
		r.Services = append(r.Services, route)
		reg.subPlugins[route.Descriptor.GetRouteId()] = route.SubID
	}

	// 3. Validate the resulting descriptors with Core's REGISTER rules.
	reg.services = r.Services
	registration := &pb.Register{CandidateConfigJson: "{}"}
	appendServiceRoutes(reg, registration)
	r.Errs = append(r.Errs, validate.Register(registration))
	return errors.Join(r.Errs...)
}

// checkServiceTargets verifies explicit ownership against the launch ID. The Broker resolves @agent.
func checkServiceTargets(root *Plugin, pluginID string) error {
	var errs []error
	for _, b := range root.services.Builders {
		if b.Target == "" && b.Name != "" {
			continue
		}
		component, _, _ := strings.Cut(b.Target, "/")
		if component != pluginID && component != "@agent" {
			errs = append(errs, fmt.Errorf("service %q does not belong to plugin %q", b.Target, pluginID))
		}
	}
	return errors.Join(errs...)
}

// appendServiceRoutes appends copies of the frozen service descriptors to registration.Routes.
func appendServiceRoutes(reg *registration, registration *pb.Register) {
	for _, service := range reg.services {
		registration.Routes = append(registration.Routes, proto.Clone(service.Descriptor).(*pb.RouteDescriptor))
	}
}

// bindServiceContext replaces c.ctx with a child context that exposes the active parent call.
func bindServiceContext(c *invocation) { c.ctx = registry.WithParent(c.ctx, c.inbound, &c.active) }

// Caller returns the direct caller's plugin ID, or an empty string for a direct Core call.
func (c *invocation) Caller() string { return c.caller }

// Reentrant reports whether this call already has the current plugin in its ancestry.
func (c *invocation) Reentrant() bool { return c.reentrant }

// Reentrant reports whether this RPC already has the current plugin in its ancestry.
func (c *RPCContext) Reentrant() bool { return c.call.Reentrant() }

// Continue requests a separate callback after this RPC handler returns successfully.
//
// Return a reference at once and finish the work in the background. The
// callback keeps this call's trusted identity, so tool calls, authorization,
// confirmation and sends inside it behave as they would in the original call.
//
//	type ReportTicket struct {
//		Accepted bool `json:"accepted"`
//	}
//
//	if err := c.Continue(func(next *sdk.ContinuationContext) error {
//		return next.Reply("The report is ready.")
//	}); err != nil {
//		return ReportTicket{}, err
//	}
//	return ReportTicket{Accepted: true}, nil
//
// Agree with the caller which side sends the final message so the chat does
// not receive two replies. The callback may run before the caller handles
// the returned result.
//
// Call Continue at most once from an active unary RPC handler; streaming
// handlers and a second call return [errcode.FailedPrecondition]. The callback
// is dropped if the handler returns an error. A nil callback returns
// [errcode.InvalidArgument]. Core limits the number of pending continuations
// per plugin and returns [errcode.ResourceExhausted] when the limit is reached.
//
// The callback has no incoming event, so [ContinuationContext.Event] returns
// nil and the message text is empty. The actor and default chat may also be empty, for example
// when a scheduled task called this RPC; the callback then cannot reply to a
// default chat or [ContinuationContext.Wait], and tools that require user
// permission or confirmation are refused. See [Starting a continuation].
//
// [Starting a continuation]: https://alonabot.github.io/en/docs/tutorial/conversation#continue-from-inside-a-handler
func (c *RPCContext) Continue(fn func(*ContinuationContext) error) error {
	return c.call.Continue(fn)
}

// serviceHandler indexes the frozen services by route ID and dispatches matching requests and their continuations.
func serviceHandler(reg *registration, functions *continuationFunctions) func(context.Context, *wire.Inbound) (wire.Response, bool) {
	routes := make(map[string]serviceRoute, len(reg.services))
	for _, service := range reg.services {
		routes[service.Descriptor.GetRouteId()] = service
	}
	return func(ctx context.Context, in *wire.Inbound) (wire.Response, bool) {
		service, ok := routes[in.Target]
		if !ok {
			return wire.Response{}, false
		}
		return invokeService(ctx, in, service, functions), true
	}
}

// invokeService validates and runs an RPC or its continuation. An encoded result can accompany a safe business error.
func invokeService(ctx context.Context, in *wire.Inbound, service serviceRoute, functions *continuationFunctions) (response wire.Response) {
	// 1. Validate the envelope and decode its input using the registered service contract before calling user code.
	request := &pb.ServiceInvocation{}
	if err := registry.Decode(in.Payload, request); err != nil {
		return dispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, err.Error())
	}
	descriptor := service.Descriptor
	if request.GetRouteId() != in.Target || request.GetEncoding() != descriptor.GetService().GetEncoding() || request.GetSchemaId() != descriptor.GetInputSchemaId() || request.GetSchemaVersion() != descriptor.GetInputSchemaVersion() {
		return dispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "service invocation does not match registered input")
	}

	// 2. Bind the parent call to the handler lifetime and log panics at the callback boundary.
	ctx = registry.WithStreamID(ctx, request.GetStreamId())
	c, finish := rpcInvocation(ctx, in, service.Plugin, service.SubID, request.GetContext())
	defer func() {
		finish()
		if p := recover(); p != nil {
			slog.Error("service handler panic", "panic", fmt.Sprint(p), "stack", string(debug.Stack()))
			response = dispatchError(pb.ErrorCode_ERROR_CODE_INTERNAL, "service panicked")
		}
		// A failed, panicked or canceled call drops the continuation it requested.
		if response.Err != nil || ctx.Err() != nil {
			c.discardContinuation()
		}
	}()

	// 3. A continuation runs only the callback registered by the original call on this route.
	if request.ContinuationOf != nil {
		c.continuation = true
		fn, ok := functions.take(request.GetContinuationOf(), in.Target)
		if !ok {
			return dispatchError(pb.ErrorCode_ERROR_CODE_NOT_FOUND, "continuation function not found")
		}
		if err := fn(c.continuationView()); err != nil {
			return invocationResponse(c, descriptor, descriptor.GetService().GetEncoding(), nil, err, "service continuation")
		}
		// A completed continuation answers with a matched HandlerOutcome, as an event continuation does.
		payload, err := registry.EncodeProtoPayload(&pb.HandlerOutcome{Matched: true})
		if err != nil {
			return dispatchError(pb.ErrorCode_ERROR_CODE_INTERNAL, "encode HandlerOutcome: "+err.Error())
		}
		return wire.Response{Payload: payload}
	}

	// 4. Use the registered encoding and schema for the result, preserving any safe business error.
	// Only unary calls may request a continuation; Core never resends a streaming call.
	c.continuations = functions
	c.inHandler = request.GetStreamId() == ""
	encoded, err := service.Invoke(serviceView{callContext{c}, sessionView{c}}, request.GetPayload(), finish)
	return invocationResponse(c, descriptor, descriptor.GetService().GetEncoding(), encoded, err, "service")
}

// rpcInvocation binds a callback to the trusted Core context until finish runs.
func rpcInvocation(ctx context.Context, in *wire.Inbound, plugin *Plugin, subID string, trusted *pb.InvocationContext) (*invocation, func()) {
	ctx, cancel := context.WithCancel(ctx)
	c := &invocation{plugin: plugin, subID: subID, ctx: ctx, inbound: in, actor: trusted.GetActor(), defaultTarget: trusted.GetDefaultTarget(), chatType: trusted.GetChatType()}
	c.freezeProfile(trusted)
	chain := trusted.GetPluginChain()
	pluginID := registry.PluginID(ctx)
	c.reentrant = slices.Contains(chain, pluginID)
	if len(chain) > 0 {
		c.caller = chain[len(chain)-1]
	}
	bindServiceContext(c)
	c.active.Store(true)
	finish := func() {
		c.active.Store(false)
		cancel()
	}
	return c, finish
}

// invocationResponse encodes any available tool or RPC result and attaches its safe error.
func invocationResponse(c *invocation, route *pb.RouteDescriptor, encoding pb.PayloadEncoding, encoded []byte, err error, endpoint string) wire.Response {
	response := wire.Response{Payload: wire.Payload{Encoding: encoding, SchemaID: route.GetOutputSchemaId(), SchemaVersion: route.GetOutputSchemaVersion(), Bytes: encoded}}
	if err != nil {
		message := endpoint + " returned an error"
		failure := dispatchError(pb.ErrorCode_ERROR_CODE_INTERNAL, message)
		var public *errcode.Error
		if errors.As(err, &public) {
			failure = dispatchError(pb.ErrorCode(public.Code), public.Message)
		} else {
			slog.Error(message, "error", err)
		}
		response.Err = failure.Err
		if encoded == nil {
			response.Payload = wire.Payload{}
		}
	}
	return response
}
