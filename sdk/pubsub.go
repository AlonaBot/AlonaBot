package sdk

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime/debug"
	"sync"
	"unicode/utf8"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/tune"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	internaldecl "github.com/AlonaBot/AlonaBot/sdk/internal/declaration"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
	"github.com/AlonaBot/AlonaBot/sdk/pubsub"
	"google.golang.org/protobuf/proto"
)

// collectSubscriptions rebuilds the subscription declarations and copies them to reg.subscriptions, returning all errors together.
func collectSubscriptions(root *Plugin, reg *registration) error {
	r := &root.subscriptions
	r.Subscriptions = nil
	r.Errs = nil
	for _, finish := range r.Pending {
		r.Errs = append(r.Errs, finish())
	}
	reg.subscriptions = r.Subscriptions
	registration := &pb.Register{CandidateConfigJson: "{}"}
	appendSubscriptionRoutes(reg, registration)
	r.Errs = append(r.Errs, validate.Register(registration))
	return errors.Join(r.Errs...)
}

// appendSubscriptionRoutes appends copies of the subscription descriptors to registration.Routes.
func appendSubscriptionRoutes(reg *registration, registration *pb.Register) {
	for _, sub := range reg.subscriptions {
		registration.Routes = append(registration.Routes, proto.Clone(sub.Descriptor).(*pb.RouteDescriptor))
	}
}

type subscriptionDelivery struct {
	env     *pb.Envelope
	release func() // returns the wire receive budget after dispatch or discard
}

// subscriptionEvents starts one worker for the Session and returns the receive loop's enqueue callback.
// The byte budget includes the running callback; the newest delivery is dropped if admitting it would exceed the budget.
func subscriptionEvents(a *activation, reg *registration) func(*pb.Envelope, func()) {
	// 1. Index registered callbacks and set up the Session queue.
	routes := make(map[string]subscriptionRoute, len(reg.subscriptions))
	for _, sub := range reg.subscriptions {
		routes[sub.Descriptor.GetBusSubscription().GetCallbackRouteId()] = sub
	}
	var mu sync.Mutex // guards the queue, byte count and ownership transfer during shutdown
	var bytes int64   // counts the payload being processed as well as queued payloads
	maxBytes := tune.Defaults().BusQueueBytes
	var queue []subscriptionDelivery
	closed := false
	wake := make(chan struct{}, 1)

	// 2. Drain the queue on one goroutine and release all pending deliveries on exit.
	go func() {
		defer func() {
			mu.Lock()
			closed = true
			pending := queue
			queue = nil
			mu.Unlock()
			for _, delivery := range pending {
				delivery.release()
			}
		}()
		for {
			mu.Lock()
			if a.lifetime.Err() != nil {
				mu.Unlock()
				return
			}
			if len(queue) == 0 {
				mu.Unlock()
				select {
				case <-wake:
				case <-a.lifetime.Done():
					return
				}
				continue
			}
			delivery := queue[0]
			queue[0] = subscriptionDelivery{}
			queue = queue[1:]
			mu.Unlock()
			invokeSubscription(a, routes, delivery)
		}
	}()

	// 3. Accept deliveries on the read loop within the readiness and byte limits.
	return func(env *pb.Envelope, release func()) {
		// Wait for readiness publication if Core has already received ACTIVATED.
		a.readyMu.Lock()
		ready := a.ready.Load() && !a.stopping.Load()
		a.readyMu.Unlock()
		if !ready {
			registry.ComponentLogger(a.lifetime).Warn(fmt.Sprintf("Dropped a bus event for route %s because the component is not ready", env.GetTarget()), "route_id", env.GetTarget())
			release()
			return
		}
		mu.Lock()
		if closed {
			mu.Unlock()
			registry.ComponentLogger(a.lifetime).Warn(fmt.Sprintf("Dropped a bus event for route %s because the subscription dispatcher stopped", env.GetTarget()), "route_id", env.GetTarget())
			release()
			return
		}
		n := int64(len(env.GetPayload()))
		if bytes+n > maxBytes {
			mu.Unlock()
			registry.ComponentLogger(a.lifetime).Warn(fmt.Sprintf("Dropped a bus event for route %s because the subscription payload budget is full", env.GetTarget()), "route_id", env.GetTarget())
			release()
			return
		}
		bytes += n
		queue = append(queue, subscriptionDelivery{env: env, release: func() {
			mu.Lock()
			bytes -= n
			mu.Unlock()
			release()
		}})
		mu.Unlock()

		// Coalesce wakes so the receive loop can continue without waiting for user code.
		select {
		case wake <- struct{}{}:
		default:
		}
	}
}

// invokeSubscription dispatches a bus event and releases its receive budget without sending a response.
func invokeSubscription(a *activation, routes map[string]subscriptionRoute, delivery subscriptionDelivery) {
	defer delivery.release()
	if !a.l.runtime.beginCallback() {
		return
	}
	defer a.l.runtime.callbacks.Done()
	env := delivery.env
	if !a.ready.Load() || a.stopping.Load() || a.lifetime.Err() != nil {
		registry.ComponentLogger(a.lifetime).Warn(fmt.Sprintf("Dropped a bus event for route %s because the component is stopping", env.GetTarget()), "route_id", env.GetTarget())
		return
	}

	// 1. Check that the delivery matches the route and payload contract. Invalid deliveries produce a log entry only.
	sub, ok := routes[env.GetTarget()]
	if !ok {
		registry.ComponentLogger(a.lifetime).Warn(fmt.Sprintf("Discarded a bus event because subscription route %s is not registered", env.GetTarget()), "route_id", env.GetTarget())
		return
	}
	ev := &pb.BusEvent{}
	if err := proto.Unmarshal(env.GetPayload(), ev); err != nil {
		registry.ComponentLogger(a.lifetime).Warn(fmt.Sprintf("Failed to decode a bus event for route %s: %v", env.GetTarget(), err), "route_id", env.GetTarget(), "error", err)
		return
	}
	spec := sub.Descriptor.GetBusSubscription()
	if ev.GetEventName() != spec.GetEventName() || ev.GetSchemaId() != spec.GetSchemaId() || ev.GetSchemaVersion() != spec.GetSchemaVersion() || ev.GetEncoding() != pb.PayloadEncoding_PAYLOAD_ENCODING_JSON || !utf8.Valid(ev.GetPayload()) {
		registry.ComponentLogger(a.lifetime).Warn(fmt.Sprintf("Bus event %s does not match the registered JSON subscription for route %s", ev.GetEventName(), env.GetTarget()), "route_id", env.GetTarget(), "event_name", ev.GetEventName())
		return
	}

	// 2. Invoke the callback with the subscriber's identity and lifetime, without an actor, default target or parent call.
	ctx, cancel := context.WithCancel(a.lifetime)
	defer enterComponentLog(ctx)()
	c := &invocation{plugin: sub.Plugin, subID: sub.SubID, ctx: ctx, inbound: &wire.Inbound{Target: env.GetTarget()}}
	c.freezeProfile(nil)
	bindServiceContext(c)
	c.active.Store(true)
	defer func() {
		c.active.Store(false)
		cancel()
		if p := recover(); p != nil {
			c.Logger().Error("subscription callback panic", "panic", fmt.Sprint(p), "stack", string(debug.Stack()))
		}
	}()
	if err := sub.Invoke(&SubscriptionContext{c.messages()}, ev.GetPayload()); err != nil {
		c.Logger().Error("subscription callback returned an error", "error", err)
	}
}

// Subscribe starts registering a callback for a typed topic.
//
// Log the status of each changed ticket.
//
//	ticketsChanged := pubsub.Topic[TicketStatus]("tickets-changed")
//	p.Subscribe(ticketsChanged).Handle(func(c *sdk.SubscriptionContext, status TicketStatus) error {
//		c.Logger().Info("A ticket changed.", "status", status.Status)
//		return nil
//	})
//
// Give a second subscriber on the same topic its own route ID.
//
//	p.Subscribe(ticketsChanged).ID("audit-ticket-changes").Handle(func(c *sdk.SubscriptionContext, status TicketStatus) error {
//		c.Logger().Info("ticket changed", "status", status.Status)
//		return nil
//	})
//
// Declare the topic with [pubsub.Topic], using a name of the form
// "plugin_id/event_name". Declare its named, non-generic payload type at
// package scope. The full topic name is the default route ID. Set a nonempty,
// unique ID to register another callback for the same topic.
//
// One worker runs all subscriptions in a Session serially. Deliveries can be
// dropped before readiness, during shutdown or when the receive budget is
// full. The SDK logs callback errors without sending a response.
//
// See [Subscribe to a broadcast].
//
// [Subscribe to a broadcast]: https://alonabot.github.io/en/docs/advanced/services#subscribe
func (p *Plugin) Subscribe[T any](topic pubsub.Event[T]) *subscriptionBuilder[T] {
	return registerSubscription[T](&p.scope, topic)
}

// Subscribe starts registering a callback owned by this subplugin.
//
//	notes := pubsub.Topic[Note]("notes")
//	sub.Subscribe(notes).Handle(func(c *sdk.SubscriptionContext, note Note) error {
//		c.Logger().Info("A note arrived.", "note", note)
//		return nil
//	})
//
// See [Plugin.Subscribe] for topic and delivery requirements.
func (s *SubPlugin) Subscribe[T any](topic pubsub.Event[T]) *subscriptionBuilder[T] {
	return registerSubscription[T](&s.scope, topic)
}

// subscriptionBuilder collects a typed subscription.
type subscriptionBuilder[T any] struct {
	scope       *pluginScope
	routeID     string
	eventName   string
	handles     int
	afterHandle bool
	handler     func(*SubscriptionContext, T) error
}

// registerSubscription preserves registration order and uses the full event name as the default route ID.
func registerSubscription[T any](scope *pluginScope, e pubsub.Event[T]) *subscriptionBuilder[T] {
	// 1. Capture the declared topic and queue its registration in declaration order.
	scope.plugin.checkRegistration()
	r := &scope.plugin.subscriptions
	name := internaldecl.Topic[T](e).Name()
	s := &subscriptionBuilder[T]{scope: scope, routeID: name, eventName: name}
	r.Pending = append(r.Pending, func() error {
		// 2. At collection, require a completed builder and resolve the input schema.
		if s.handles != 1 || s.afterHandle {
			return fmt.Errorf("subscription route %q has invalid Handle sequence", s.routeID)
		}
		if s.handler == nil {
			return fmt.Errorf("handler for subscription route %q is nil", s.routeID)
		}
		handler := s.handler // Freeze the callback for this Session.
		id, version, err := registry.JSONType[T]()
		if err != nil {
			return fmt.Errorf("subscription route %q: %w", s.routeID, err)
		}
		id = registry.SchemaID(scope.plugin.binding.Resources.ServiceSchemas, scope.plugin.binding.Entry, id)

		// 3. Publish the descriptor and decoder together so delivery uses the same payload type.
		r.Subscriptions = append(r.Subscriptions, subscriptionRoute{Plugin: scope.plugin, SubID: scope.subID, Descriptor: &pb.RouteDescriptor{
			RouteId: s.routeID, Kind: pb.RouteKind_ROUTE_KIND_BUS_SUBSCRIPTION, DefaultEnabled: true,
			Spec: &pb.RouteDescriptor_BusSubscription{BusSubscription: &pb.BusSubscriptionSpec{EventName: s.eventName, SchemaId: id, SchemaVersion: version, CallbackRouteId: s.routeID}},
		}, Invoke: func(c *SubscriptionContext, payload []byte) error {
			var input T
			if err := json.Unmarshal(payload, &input); err != nil {
				c.Logger().Warn("decode bus event payload failed", "error", err)
				return nil
			}
			return handler(c, input)
		}})
		return nil
	})
	return s
}

// ID overrides the route ID, which defaults to the full event name.
//
//	notes := pubsub.Topic[Note]("notes")
//	p.Subscribe(notes).ID("log-notes").Handle(func(c *sdk.SubscriptionContext, note Note) error {
//		c.Logger().Info("A note arrived.", "note", note)
//		return nil
//	})
//
// routeID must be nonempty and unique among the plugin's routes. Call ID before
// Handle. Run reports changes made after Handle during registration.
func (s *subscriptionBuilder[T]) ID(routeID string) *subscriptionBuilder[T] {
	s.scope.plugin.checkRegistration()
	if s.handles != 0 {
		s.afterHandle = true
	}
	s.routeID = routeID
	return s
}

// Handle binds the callback and ends registration. An invocation has no actor or default target.
//
//	notes := pubsub.Topic[Note]("notes")
//	p.Subscribe(notes).Handle(func(c *sdk.SubscriptionContext, note Note) error {
//		c.Logger().Info("A note arrived.", "note", note)
//		return nil
//	})
//
// Run rejects missing, repeated and nil callbacks.
func (s *subscriptionBuilder[T]) Handle(h func(*SubscriptionContext, T) error) {
	s.scope.plugin.checkRegistration()
	s.handles++
	s.handler = h
}

var _ Builder[func(*SubscriptionContext, int) error] = (*subscriptionBuilder[int])(nil)
