package sdk

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	eventapi "github.com/AlonaBot/AlonaBot/sdk/event"
	"github.com/AlonaBot/AlonaBot/sdk/internal/convert"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
	"github.com/AlonaBot/AlonaBot/sdk/message"
	permissionapi "github.com/AlonaBot/AlonaBot/sdk/permission"
	"google.golang.org/protobuf/proto"
)

type hookRoute struct {
	scope       *pluginScope
	permission  permissionapi.Permission
	id          string
	phase       pb.HookPhase
	event       eventapi.Type
	priority    int32
	preEvent    func(*invocation) (*pb.EventPayload, error)
	beforeSend  func(*BeforeSendContext, string, message.Chain) (message.Chain, error)
	afterSend   func(*AfterSendContext, string, *message.SendResult, error) error
	handles     int
	afterHandle bool
	idSet       bool
}

// addHook records a pending hook in the plugin or subplugin's registration scope.
func (r *pluginScope) addHook(id string, phase pb.HookPhase, event eventapi.Type) *hookRoute {
	r.plugin.checkRegistration()
	route := &hookRoute{scope: r, id: id, phase: phase, event: event}
	r.plugin.hooks = append(r.plugin.hooks, route)
	return route
}

// touch marks options applied after Handle as invalid while registration is open.
func (r *hookRoute) touch() {
	r.scope.plugin.checkRegistration()
	if r.handles != 0 {
		r.afterHandle = true
	}
}

// BeforeSend starts a hook that can rewrite or reject an outgoing message.
//
// Add a footer to messages sent to the announcements chat.
//
//	p.BeforeSend().Handle(func(_ *sdk.BeforeSendContext, to string, chain message.Chain) (message.Chain, error) {
//		if to != "mybot:group:42" {
//			return nil, nil
//		}
//		return append(chain, message.Text(" — Operations")), nil
//	})
//
// Reject a delivery that contains an internal-only marker.
//
//	p.BeforeSend().ID("reject-internal").Handle(func(_ *sdk.BeforeSendContext, _ string, chain message.Chain) (message.Chain, error) {
//		if strings.Contains(chain.Text(), "[internal]") {
//			return nil, errcode.PermissionDenied.New("message is marked internal")
//		}
//		return nil, nil
//	})
//
// See [Before sending].
//
// [Before sending]: https://alonabot.github.io/en/docs/advanced/hooks#before-and-after-sending-beforesend-and-aftersend
func (p *Plugin) BeforeSend() *BeforeSendBuilder {
	return &BeforeSendBuilder{route: p.scope.addHook("", pb.HookPhase_HOOK_PHASE_BEFORE_SEND, nil)}
}

// BeforeSend starts an outgoing message hook in the subplugin's configuration scope.
//
//	sub.BeforeSend().Handle(func(c *sdk.BeforeSendContext, _ string, chain message.Chain) (message.Chain, error) {
//		return append(chain, message.Text("!")), nil
//	})
//
// See [Plugin.BeforeSend] for more examples.
func (s *SubPlugin) BeforeSend() *BeforeSendBuilder {
	return &BeforeSendBuilder{route: s.scope.addHook("", pb.HookPhase_HOOK_PHASE_BEFORE_SEND, nil)}
}

// BeforeSendBuilder registers a hook that can rewrite or reject an outgoing message.
type BeforeSendBuilder struct{ route *hookRoute }

var _ Builder[func(*BeforeSendContext, string, message.Chain) (message.Chain, error)] = (*BeforeSendBuilder)(nil)

// ID sets a stable hook route ID. Registration rejects an empty or duplicate ID.
//
//	p.BeforeSend().ID("rewrite").
//		Handle(func(c *sdk.BeforeSendContext, _ string, chain message.Chain) (message.Chain, error) {
//			return append(chain, message.Text("!")), nil
//		})
func (b *BeforeSendBuilder) ID(routeID string) *BeforeSendBuilder {
	b.route.touch()
	b.route.id = routeID
	b.route.idSet = true
	return b
}

// Priority sets hook order. Lower values run first.
//
//	p.BeforeSend().Priority(-1).
//		Handle(func(c *sdk.BeforeSendContext, _ string, chain message.Chain) (message.Chain, error) {
//			return append(chain, message.Text("!")), nil
//		})
func (b *BeforeSendBuilder) Priority(p int32) *BeforeSendBuilder {
	b.route.touch()
	b.route.priority = p
	return b
}

// Handle registers a callback to inspect or rewrite an outgoing chain.
//
//	p.BeforeSend().Handle(func(_ *sdk.BeforeSendContext, _ string, chain message.Chain) (message.Chain, error) {
//		return append(chain, message.Text("!")), nil
//	})
//
// Returning a nil chain preserves the current content. An error rejects the operation.
// Registration requires a single non-nil callback.
func (b *BeforeSendBuilder) Handle(h func(c *BeforeSendContext, to string, m message.Chain) (message.Chain, error)) {
	b.route.scope.plugin.checkRegistration()
	b.route.handles++
	b.route.beforeSend = h
}

// AfterSend starts a hook that observes the result of an outgoing operation.
//
// Record receipt references for deliveries that returned them.
//
//	p.AfterSend().Handle(func(c *sdk.AfterSendContext, to string, receipt *message.SendResult, _ error) error {
//		if receipt != nil {
//			slog.Info("delivery receipt", "session", to, "refs", receipt.Refs())
//		}
//		return nil
//	})
//
// Log delivery outcomes ahead of hooks with the default priority.
//
//	p.AfterSend().ID("delivery-metrics").Priority(-1).
//		Handle(func(c *sdk.AfterSendContext, to string, _ *message.SendResult, sendErr error) error {
//			slog.Info("The delivery attempt finished.", "session", to, "error", sendErr)
//			return nil
//		})
//
// See [After sending].
//
// [After sending]: https://alonabot.github.io/en/docs/advanced/hooks#before-and-after-sending-beforesend-and-aftersend
func (p *Plugin) AfterSend() *AfterSendBuilder {
	return &AfterSendBuilder{route: p.scope.addHook("", pb.HookPhase_HOOK_PHASE_AFTER_SEND, nil)}
}

// AfterSend starts an outgoing result hook in the subplugin's configuration scope.
//
//	sub.AfterSend().Handle(func(c *sdk.AfterSendContext, to string, _ *message.SendResult, sendErr error) error {
//		slog.Info("The delivery attempt finished.", "session", to, "error", sendErr)
//		return nil
//	})
//
// See [Plugin.AfterSend] for more examples.
func (s *SubPlugin) AfterSend() *AfterSendBuilder {
	return &AfterSendBuilder{route: s.scope.addHook("", pb.HookPhase_HOOK_PHASE_AFTER_SEND, nil)}
}

// AfterSendBuilder registers a hook that observes an outgoing result.
type AfterSendBuilder struct{ route *hookRoute }

var _ Builder[func(*AfterSendContext, string, *message.SendResult, error) error] = (*AfterSendBuilder)(nil)

// ID sets a stable hook route ID. Registration rejects an empty or duplicate ID.
//
//	p.AfterSend().ID("observe").
//		Handle(func(c *sdk.AfterSendContext, to string, _ *message.SendResult, sendErr error) error {
//			slog.Info("The delivery attempt finished.", "session", to, "error", sendErr)
//			return nil
//		})
func (b *AfterSendBuilder) ID(routeID string) *AfterSendBuilder {
	b.route.touch()
	b.route.id = routeID
	b.route.idSet = true
	return b
}

// Priority sets hook order. Lower values run first.
//
//	p.AfterSend().Priority(-1).
//		Handle(func(c *sdk.AfterSendContext, to string, _ *message.SendResult, sendErr error) error {
//			slog.Info("The delivery attempt finished.", "session", to, "error", sendErr)
//			return nil
//		})
func (b *AfterSendBuilder) Priority(p int32) *AfterSendBuilder {
	b.route.touch()
	b.route.priority = p
	return b
}

// Handle registers a callback that observes the final result and error.
//
//	p.AfterSend().Handle(func(c *sdk.AfterSendContext, to string, _ *message.SendResult, sendErr error) error {
//		if sendErr != nil {
//			slog.Warn("The outgoing operation failed", "session", to, "error", sendErr)
//		}
//		return nil
//	})
//
// Core logs errors returned by the callback and preserves the original result.
// Registration requires a single non-nil callback.
func (b *AfterSendBuilder) Handle(h func(c *AfterSendContext, to string, res *message.SendResult, sendErr error) error) {
	b.route.scope.plugin.checkRegistration()
	b.route.handles++
	b.route.afterSend = h
}

// collectHooks freezes hooks and their owning scopes, reporting invalid declarations and conflicts.
func collectHooks(root *Plugin, reg *registration) error {
	// 1. Reserve existing route IDs before collecting hooks.
	seen := make(map[string]bool)
	for _, route := range buildRegister(reg, "{}", nil).Routes {
		seen[route.GetRouteId()] = true
	}

	// 2. Validate pending hooks before freezing their route and subplugin scope.
	var errs []error
	for _, pending := range root.hooks {
		route := *pending
		if !route.idSet {
			switch route.phase {
			case pb.HookPhase_HOOK_PHASE_PRE_EVENT:
				route.id = "pre_event:" + route.event.Name()
			case pb.HookPhase_HOOK_PHASE_BEFORE_SEND:
				route.id = "before_send"
			case pb.HookPhase_HOOK_PHASE_AFTER_SEND:
				route.id = "after_send"
			}
		}

		if route.phase == pb.HookPhase_HOOK_PHASE_PRE_EVENT {
			if err := route.event.Check(); err != nil {
				errs = append(errs, fmt.Errorf("hook route %q: %w", route.id, err))
				continue
			}
		}

		if route.handles != 1 || route.afterHandle || (route.preEvent == nil && route.beforeSend == nil && route.afterSend == nil) {
			errs = append(errs, fmt.Errorf("hook route %q: expected exactly one Handle with a non-nil callback (%d calls)", route.id, route.handles))
			continue
		}
		if route.id == "" || seen[route.id] {
			errs = append(errs, fmt.Errorf("hook route %q has empty or duplicate route_id; use .ID to distinguish routes", route.id))
			continue
		}
		seen[route.id] = true

		collected := route
		if inherited := route.scope.commands.permission; inherited != nil {
			collected.permission = *inherited
		}
		if err := checkPermission(collected.permission); err != nil {
			errs = append(errs, fmt.Errorf("hook route %q: %w", route.id, err))
			continue
		}
		reg.hooks = append(reg.hooks, collected)
		reg.subPlugins[route.id] = route.scope.subID
	}

	return errors.Join(errs...)
}

// appendHookRoutes adds collected hooks to REGISTER, including event filters for PreEvent hooks.
func appendHookRoutes(reg *registration, registration *pb.Register) {
	for _, route := range reg.hooks {
		spec := &pb.HookSpec{Phase: route.phase}
		if route.phase == pb.HookPhase_HOOK_PHASE_PRE_EVENT {
			spec.EventTypeFilter = []string{route.event.Name()}
		}

		registration.Routes = append(registration.Routes, &pb.RouteDescriptor{RouteId: route.id, Kind: pb.RouteKind_ROUTE_KIND_HOOK, Priority: route.priority, RequiredPermissions: route.permission.Names(), Spec: &pb.RouteDescriptor_Hook{Hook: spec}})
	}
}

type editingContextKey struct{}

// editingRef returns the edited message reference, or an empty string outside an edit hook.
func (c *invocation) editingRef() string {
	ref, _ := c.ctx.Value(editingContextKey{}).(string)
	return ref
}

// hookHandler dispatches by frozen route ID and returns false for an unknown route.
func hookHandler(reg *registration) func(context.Context, *wire.Inbound) (wire.Response, bool) {
	routes := make(map[string]hookRoute, len(reg.hooks))
	for _, route := range reg.hooks {
		routes[route.id] = route
	}
	return func(ctx context.Context, in *wire.Inbound) (wire.Response, bool) {
		route, ok := routes[in.Target]
		if !ok {
			return wire.Response{}, false
		}
		return invokeHook(ctx, in, route), true
	}
}

// invokeHook runs the requested hook and returns its result or safe error to Core.
func invokeHook(ctx context.Context, in *wire.Inbound, route hookRoute) (response wire.Response) {
	// 1. Decode the phase-specific request and open the hook's invocation lifetime.
	var request proto.Message
	switch route.phase {
	case pb.HookPhase_HOOK_PHASE_PRE_EVENT:
		request = &pb.PreEventRequest{}
	case pb.HookPhase_HOOK_PHASE_BEFORE_SEND:
		request = &pb.BeforeSendRequest{}
	case pb.HookPhase_HOOK_PHASE_AFTER_SEND:
		request = &pb.AfterSendRequest{}
	}
	if err := registry.Decode(in.Payload, request); err != nil {
		return dispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, err.Error())
	}
	if request.(interface{ GetRouteId() string }).GetRouteId() != in.Target {
		return dispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "hook route_id does not match target")
	}
	ctx, cancel := context.WithCancel(ctx)
	scope, _ := ctx.Value(pluginContextKey{}).(pluginScope)
	c := &invocation{plugin: scope.plugin, subID: scope.subID, ctx: ctx, inbound: in}
	c.freezeProfile(request.(interface{ GetContext() *pb.InvocationContext }).GetContext())
	bindServiceContext(c)
	c.active.Store(true)
	defer func() {
		c.propagationMu.Lock()
		c.active.Store(false)
		c.propagationMu.Unlock()
		cancel()
		if p := recover(); p != nil {
			slog.Error("hook panic", "panic", fmt.Sprint(p), "stack", string(debug.Stack()))
			response = dispatchError(pb.ErrorCode_ERROR_CODE_INTERNAL, "hook panicked")
		}
	}()

	// 2. Expose the context for this phase and encode any replacement the phase permits.
	var result proto.Message
	var err error
	switch request := request.(type) {
	case *pb.PreEventRequest:
		c.event = request.Event
		if request.GetEvent().GetEventType() != route.event.Name() {
			return dispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "pre-event type does not match registered filter")
		}
		out := &pb.PreEventResult{Propagation: pb.Propagation_PROPAGATION_CONTINUE}
		out.EventPayload, err = route.preEvent(c)
		c.propagationMu.Lock()
		if c.stopped {
			out.Propagation = pb.Propagation_PROPAGATION_STOP
		}
		c.active.Store(false)
		c.propagationMu.Unlock()
		result = out
	case *pb.BeforeSendRequest:
		bindOutboundHook(c, request.Context, request.Operation, request.Target, request.GetEditedPlatformMessageId())
		var chain message.Chain
		chain, err = route.beforeSend(&BeforeSendContext{outboundContext{callContext{c}, sessionView{c}}}, convert.SessionFromProto(request.Target), convert.ChainFromProto(request.Chain, request.Target))
		out := &pb.BeforeSendResult{}
		if err == nil && chain != nil {
			out.Chain, err = convert.ChainToProto(chain, request.Target)
		}
		result = out
	case *pb.AfterSendRequest:
		bindOutboundHook(c, request.Context, request.Operation, request.Target, request.GetEditedPlatformMessageId())
		var sendErr error
		if request.Error != nil {
			sendErr = convert.ErrorFromProto(request.Error)
		}
		err = route.afterSend(&AfterSendContext{outboundContext{callContext{c}, sessionView{c}}}, convert.SessionFromProto(request.Target), convert.SendResultFromProto(request.Result), sendErr)
		result = &pb.AfterSendResult{}
	}

	// 3. Return a safe callback error or encode the phase result.
	if err != nil {
		var public *Error
		if errors.As(err, &public) {
			return wire.Response{Err: convert.ErrorToProto(public)}
		}
		slog.Error("hook returned an error", "error", err)
		return dispatchError(pb.ErrorCode_ERROR_CODE_INTERNAL, "hook returned an error")
	}
	payload, err := registry.EncodeProtoPayload(result)
	if err != nil {
		return dispatchError(pb.ErrorCode_ERROR_CODE_INTERNAL, "encode hook result: "+err.Error())
	}
	return wire.Response{Payload: payload}
}

// bindOutboundHook binds the trusted actor, target, and chat type, including the message reference for edits.
func bindOutboundHook(c *invocation, invocation *pb.InvocationContext, op pb.SendOperation, target *pb.Target, edited string) {
	c.actor = invocation.GetActor()
	c.defaultTarget = invocation.GetDefaultTarget()
	c.chatType = invocation.GetChatType()
	if op == pb.SendOperation_SEND_OPERATION_EDIT {
		c.ctx = context.WithValue(c.ctx, editingContextKey{}, message.Ref(convert.SessionFromProto(target), edited))
	}
}
