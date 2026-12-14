package sdk

import (
	"context"
	"errors"
	"fmt"
	"runtime/debug"
	"slices"
	"strings"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/wire"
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
			r.Errs = append(r.Errs, fmt.Errorf("service %q has an invalid declaration", b.Target))
			continue
		}
		if seen[b.Name] {
			r.Errs = append(r.Errs, fmt.Errorf("service %q registered twice", b.Name))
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

type rpcContextKey struct{}

// bindServiceContext replaces c.ctx with a child context that exposes the active parent call.
func bindServiceContext(c *invocation) { c.ctx = context.WithValue(c.ctx, rpcContextKey{}, c) }

// Caller returns the direct caller's plugin ID, or an empty string for a direct Core call.
func (c *invocation) Caller() string { return c.caller }

// Reentrant reports whether this call already has the current plugin in its ancestry.
func (c *invocation) Reentrant() bool { return c.reentrant }

// Reentrant reports whether this RPC already has the current plugin in its ancestry.
func (c *RPCContext) Reentrant() bool { return c.call.Reentrant() }

// serviceHandler indexes the frozen services by route ID and dispatches matching requests.
func serviceHandler(reg *registration) func(context.Context, *wire.Inbound) (wire.Response, bool) {
	routes := make(map[string]serviceRoute, len(reg.services))
	for _, service := range reg.services {
		routes[service.Descriptor.GetRouteId()] = service
	}
	return func(ctx context.Context, in *wire.Inbound) (wire.Response, bool) {
		service, ok := routes[in.Target]
		if !ok {
			return wire.Response{}, false
		}
		return invokeService(ctx, in, service), true
	}
}

// invokeService validates and runs an RPC. An encoded result can accompany a safe business error.
func invokeService(ctx context.Context, in *wire.Inbound, service serviceRoute) (response wire.Response) {
	// 1. Validate the envelope and decode its input using the registered service contract before calling user code.
	request := &pb.ServiceInvocation{}
	if err := decodeInvocation(in.Payload, request); err != nil {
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
			c.Logger().Error("service handler panic", "panic", fmt.Sprint(p), "stack", string(debug.Stack()))
			response = dispatchError(pb.ErrorCode_ERROR_CODE_INTERNAL, "service panicked")
		}
	}()

	// 3. Use the registered encoding and schema for the result, preserving any safe business error.
	encoded, err := service.Invoke(serviceView{callContext{c}, sessionView{c}}, request.GetPayload(), finish)
	return invocationResponse(c, descriptor, descriptor.GetService().GetEncoding(), encoded, err, "service")
}

// rpcInvocation binds a callback to the trusted Core context until finish runs.
func rpcInvocation(ctx context.Context, in *wire.Inbound, plugin *Plugin, subID string, trusted *pb.InvocationContext) (*invocation, func()) {
	ctx, cancel := context.WithCancel(ctx)
	c := &invocation{plugin: plugin, subID: subID, ctx: ctx, inbound: in, actor: trusted.GetActor(), defaultTarget: trusted.GetDefaultTarget(), chatType: trusted.GetChatType()}
	c.freezeProfile(trusted)
	chain := trusted.GetPluginChain()
	pluginID, _, _, _ := registry.Runtime(ctx)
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
		var public *Error
		if errors.As(err, &public) {
			failure = dispatchError(pb.ErrorCode(public.Code), public.Message)
		} else {
			c.Logger().Error(message, "error", err)
		}
		response.Err = failure.Err
		if encoded == nil {
			response.Payload = wire.Payload{}
		}
	}
	return response
}

// callService invokes an RPC under the active parent call and retains any partial result on error.
func callService(ctx context.Context, session *wire.Session, target string, payload wire.Payload) (wire.Payload, error) {
	parent, err := registry.ActiveParent(ctx)
	if err != nil {
		return wire.Payload{}, err
	}

	request := wire.Request{Target: target, Payload: payload}
	if parent != nil {
		request.ParentCallID = parent.CallID
		request.TraceID = parent.TraceID
	}
	response, err := session.Call(ctx, request)
	if err != nil {
		info := err.(*wire.CallError).ErrorInfo
		return response.Payload, &Error{Code: errcode.Code(validate.PublicCode(info.GetCode())), Message: info.GetSafeMessage()}
	}
	return response.Payload, nil
}
