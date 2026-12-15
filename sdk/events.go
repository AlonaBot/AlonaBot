package sdk

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/event"
	"github.com/AlonaBot/AlonaBot/sdk/message"
	permissionapi "github.com/AlonaBot/AlonaBot/sdk/permission"
)

const commandRoutePrefix = "cmd."

// eventRoute binds the route descriptor and its type-erased dispatch entry.
type eventRoute struct {
	RouteID       string
	EventType     event.Type
	invoke        func(*invocation, string) error
	permission    permissionapi.Permission
	rules         []Rule
	filter        *event.MessageFilter
	continuation  bool
	actionID      string
	actionVersion uint32
	subID         string
	Priority      int32
}

// eventRegistry collects pending routes in registration order.
type eventRegistry struct {
	builders []*eventBuilder
	events   []eventRoute
	errs     []error
	seen     map[string]bool
}

// eventBuilder holds the shared registration state across a builder chain.
type eventBuilder struct {
	plugin      *Plugin
	route       eventRoute
	permission  *permissionapi.Permission
	buttonGroup *CommandGroup // Only button routes consult their scope for a default.
	handles     int
	afterHandle bool
	filterAgain bool
	idSet       bool
}

// on starts an event route in the owning plugin or subplugin.
func (r *pluginScope) on(routeID string, declaration event.Type) *eventBuilder {
	p := r.plugin
	p.checkRegistration()
	b := &eventBuilder{plugin: p, route: eventRoute{RouteID: routeID, EventType: declaration, subID: r.subID}}
	p.events.builders = append(p.events.builders, b)
	return b
}

// touch marks changes after Handle as invalid.
func (b *eventBuilder) touch() {
	b.plugin.checkRegistration()
	b.afterHandle = b.afterHandle || b.handles != 0
}

// handle installs the dispatch entry and verifies that it belongs to the active builder.
func (b *eventBuilder) handle(invoke func(*invocation, string) error, continuation bool) {
	b.plugin.checkRegistration()
	b.handles++
	b.afterHandle = b.afterHandle || b.route.continuation != continuation
	b.route.invoke = invoke
}

// continueRoute selects a separate continuation invocation for this route.
func (b *eventBuilder) continueRoute() {
	b.touch()
	b.route.continuation = true
}

// eventSettings shares options across event builders while preserving the receiver type.
type eventSettings[Self any] struct {
	state *eventBuilder
	self  Self
}

// ID sets a stable route ID. An empty or duplicate ID fails registration.
//
//	p.On(event.MemberJoined).ID("greet").Handle(func(c *sdk.EventContext, e *message.MemberPayload) error {
//		return c.Reply("Welcome " + e.MemberExternalUserID)
//	})
func (b *eventSettings[Self]) ID(id string) Self {
	b.state.touch()
	b.state.route.RouteID, b.state.idSet = id, true
	return b.self
}

// Priority sets dispatch order within an event. Lower values run first.
//
//	p.On(event.MemberJoined).Priority(-1).Handle(func(c *sdk.EventContext, e *message.MemberPayload) error {
//		return c.Reply("Welcome " + e.MemberExternalUserID)
//	})
func (b *eventSettings[Self]) Priority(priority int32) Self {
	b.state.touch()
	b.state.route.Priority = priority
	return b.self
}

// Rule appends checks in call order. All rules must match before dispatch;
// evaluation stops at the first mismatch or error, and the error is returned
// unchanged.
//
//	p.OnAccount(event.BotOnline).Rule(rule.FromAdapterIDs("telegram")).
//		Handle(func(c *sdk.AccountContext) error {
//			c.Logger().Info("The bot is online.", "instance", c.Instance())
//			return nil
//		})
func (b *eventSettings[Self]) Rule(rules ...Rule) Self {
	b.state.touch()
	b.state.route.rules = append(b.state.route.rules, rules...)
	return b.self
}

// conversationEventSettings adds the conversation route's permission option.
type conversationEventSettings[Self any] struct{ eventSettings[Self] }

// Permission sets the actor permissions accepted by the route.
//
//	p.On(event.MemberJoined).Permission(permission.User).
//		Handle(func(c *sdk.EventContext, e *message.MemberPayload) error {
//			return c.Reply("Welcome " + e.MemberExternalUserID)
//		})
func (b *conversationEventSettings[Self]) Permission(permission permissionapi.Permission) Self {
	b.state.touch()
	b.state.permission = &permission
	return b.self
}

// eventRouteContext selects the callback view for an event.
type eventRouteContext interface {
	*EventContext | *MessageContext | *AccountContext | *ContinuationContext
}

// eventCallback accepts a handler with an optional payload argument.
type eventCallback[C eventRouteContext, P any] interface {
	~func(C) error | ~func(C, P) error
}

// eventSubscriber carries the payload type of a conversation event.
type eventSubscriber[P any] interface {
	event.Type
	Subscribe() P
}

// accountSubscriber carries the payload type of an account event.
type accountSubscriber[P any] interface {
	event.Type
	SubscribeAccount() P
}

// EventBuilder registers a conversation event with an EventContext callback.
type EventBuilder[P any] = conversationEventBuilder[*EventContext, P]

type conversationEventBuilder[C eventRouteContext, P any] struct {
	conversationEventSettings[*conversationEventBuilder[C, P]]
}

var (
	_ RouteBuilder[*EventBuilder[*message.MemberPayload]]                                   = (*EventBuilder[*message.MemberPayload])(nil)
	_ RouteBuilder[*conversationEventBuilder[*ContinuationContext, *message.MemberPayload]] = (*conversationEventBuilder[*ContinuationContext, *message.MemberPayload])(nil)
)

// newConversationEventBuilder binds a callback context to the shared state.
func newConversationEventBuilder[C eventRouteContext, P any](state *eventBuilder) *conversationEventBuilder[C, P] {
	b := &conversationEventBuilder[C, P]{}
	b.state, b.self = state, b
	return b
}

// Continue runs the callback in a separate continuation with its original payload.
//
//	p.On(event.MemberJoined).Continue().
//		Handle(func(c *sdk.ContinuationContext, e *message.MemberPayload) error {
//			return c.Reply("Welcome " + e.MemberExternalUserID)
//		})
func (b *conversationEventBuilder[C, P]) Continue() *conversationEventBuilder[*ContinuationContext, P] {
	b.state.continueRoute()
	return newConversationEventBuilder[*ContinuationContext, P](b.state)
}

// Handle registers an event callback with or without a payload argument.
//
//	p.On(event.MemberJoined).Handle(func(c *sdk.EventContext, e *message.MemberPayload) error {
//		return c.Reply("Welcome " + e.MemberExternalUserID)
//	})
//
// Registration rejects nil handlers, repeated calls, and options set after Handle.
func (b *conversationEventBuilder[C, P]) Handle[H eventCallback[C, P]](h H) {
	bindEventHandler[C, P](b.state, h)
}

// MessageBuilder registers a new message with a MessageContext callback and optional Core filter.
type MessageBuilder = messageEventBuilder[*MessageContext]

type messageEventBuilder[C eventRouteContext] struct {
	conversationEventSettings[*messageEventBuilder[C]]
}

var (
	_ RouteBuilder[*MessageBuilder]                            = (*MessageBuilder)(nil)
	_ RouteBuilder[*messageEventBuilder[*ContinuationContext]] = (*messageEventBuilder[*ContinuationContext])(nil)
)

// newMessageEventBuilder binds a new-message callback context to the shared state.
func newMessageEventBuilder[C eventRouteContext](state *eventBuilder) *messageEventBuilder[C] {
	b := &messageEventBuilder[C]{}
	b.state, b.self = state, b
	return b
}

// Continue runs the new-message callback in a separate continuation.
//
//	p.OnMessage().Continue().Handle(func(c *sdk.ContinuationContext) error { return c.Reply("Hello!") })
func (b *messageEventBuilder[C]) Continue() *messageEventBuilder[*ContinuationContext] {
	b.state.continueRoute()
	return newMessageEventBuilder[*ContinuationContext](b.state)
}

// Handle registers a new-message callback with or without a payload argument.
//
//	p.OnMessage().Handle(func(c *sdk.MessageContext) error { return c.Reply(c.Text()) })
//
// Registration rejects nil handlers, repeated calls, and options set after Handle.
func (b *messageEventBuilder[C]) Handle[H eventCallback[C, *message.CreatedPayload]](h H) {
	bindEventHandler[C, *message.CreatedPayload](b.state, h)
}

type accountEventBuilder[P any] struct {
	eventSettings[*accountEventBuilder[P]]
}

// newAccountEventBuilder binds an account event to its registration state.
func newAccountEventBuilder[P any](state *eventBuilder) *accountEventBuilder[P] {
	b := &accountEventBuilder[P]{}
	b.state, b.self = state, b
	return b
}

// Handle registers an account callback with or without a payload argument.
//
//	p.OnAccount(event.BotOnline).Handle(func(c *sdk.AccountContext) error {
//		c.Logger().Info("The bot is online", "instance", c.Instance())
//		return nil
//	})
//
// Registration rejects nil handlers, repeated calls, and options set after Handle.
func (b *accountEventBuilder[P]) Handle[H eventCallback[*AccountContext, P]](h H) {
	bindEventHandler[*AccountContext, P](b.state, h)
}

// bindEventHandler normalizes named callbacks once, leaving dispatch fully typed.
func bindEventHandler[C eventRouteContext, P any, H eventCallback[C, P]](state *eventBuilder, h H) {
	var context C
	_, continuation := any(context).(*ContinuationContext)
	var invoke func(*invocation, string) error
	switch {
	case h == nil:
	case reflect.TypeFor[H]().NumIn() == 1:
		handler := reflect.ValueOf(h).Convert(reflect.TypeFor[func(C) error]()).Interface().(func(C) error)
		decl := state.route.EventType
		invoke = func(c *invocation, _ string) error {
			// Context-only extension handlers historically inspect the raw event themselves.
			if !decl.IsAdapter() && !matchesStandardPayload(c.Event().Payload, decl) {
				return logEventPayloadMismatch(c)
			}
			return handler(eventCallbackContext[C](c))
		}
	default:
		handler := reflect.ValueOf(h).Convert(reflect.TypeFor[func(C, P) error]()).Interface().(func(C, P) error)
		invoke = bindEventPayload(state.route.EventType, handler)
	}
	state.handle(invoke, continuation)
}

// eventCallbackContext selects the view set by the builder's type argument.
func eventCallbackContext[C eventRouteContext](c *invocation) C {
	var context C
	switch any(context).(type) {
	case *MessageContext:
		return any(&MessageContext{c.handlerView()}).(C)
	case *AccountContext:
		return any(&AccountContext{c.accountView()}).(C)
	case *ContinuationContext:
		return any(c.continuationView()).(C)
	default:
		return any(&EventContext{c.routeEventView()}).(C)
	}
}

// bindEventPayload decodes the declared payload and preserves existing mismatch handling.
func bindEventPayload[C eventRouteContext, P any](decl event.Type, handler func(C, P) error) func(*invocation, string) error {
	return func(c *invocation, routeID string) error {
		payload := c.Event().Payload
		if !decl.IsAdapter() {
			if !matchesStandardPayload(payload, decl) {
				return logEventPayloadMismatch(c)
			}
			return handler(eventCallbackContext[C](c), any(payload).(P))
		}

		raw, ok := payload.(*message.AdapterEventPayload)
		if !ok {
			return logEventPayloadMismatch(c)
		}
		if raw.Version != decl.Version() {
			c.Logger().Warn("adapter event version mismatch", "route_id", routeID, "version", raw.Version, "expected_version", decl.Version())
			return nil
		}
		decoded, err := decodeAdapterPayload[P](decl, raw.PayloadJSON)
		if err != nil {
			c.Logger().Warn("decode adapter event", "route_id", routeID, "event_type", decl.Name(), "error_type", fmt.Sprintf("%T", err))
			return nil
		}
		return handler(eventCallbackContext[C](c), decoded)
	}
}

// matchesStandardPayload checks that an incoming payload is a non-nil pointer of the declared type.
func matchesStandardPayload(payload message.Payload, declaration event.Type) bool {
	return payload != nil && reflect.TypeOf(payload) == declaration.PayloadType() && !reflect.ValueOf(payload).IsNil()
}

// decodeAdapterPayload allocates a zero payload before decoding, preserving the result for JSON null.
func decodeAdapterPayload[P any](declaration event.Type, raw string) (P, error) {
	decoded := reflect.New(declaration.PayloadType().Elem()).Interface().(P)
	return decoded, json.Unmarshal([]byte(raw), decoded)
}

// logEventPayloadMismatch reports that Core delivered a payload of the wrong type.
func logEventPayloadMismatch(c *invocation) error {
	c.Logger().Error("event payload type mismatch")
	return errcode.Internal.New("event payload type mismatch")
}

// collect rebuilds the registered routes and reports invalid builder chains, permissions, rules, and filters.
func (r *eventRegistry) collect() {
	r.events = nil
	r.errs = nil

	for _, b := range r.builders {
		// 1. Resolve the route ID and check the builder sequence and reserved prefix.
		route := b.route
		if route.RouteID == "" && !b.idSet {
			route.RouteID = route.EventType.Name()
		}
		button := b.buttonGroup != nil
		if b.handles != 1 || b.afterHandle || (strings.HasPrefix(route.RouteID, buttonRoutePrefix) && !button) || (button && (route.actionID == "" || route.actionVersion == 0)) {
			r.errs = append(r.errs, fmt.Errorf("event route %q has invalid Handle sequence", route.RouteID))
			continue
		}

		// 2. Validate policies and filters before freezing the route.
		required := b.permission
		if button {
			required = b.buttonGroup.resolvePermission(required)
		}
		if required != nil {
			route.permission = *required
		}
		if err := checkPermission(route.permission); err != nil {
			r.errs = append(r.errs, fmt.Errorf("event route %q: %w", route.RouteID, err))
			continue
		}
		if err := checkRules(route.rules); err != nil {
			r.errs = append(r.errs, fmt.Errorf("event route %q: %w", route.RouteID, err))
			continue
		}
		if b.filterAgain {
			r.errs = append(r.errs, fmt.Errorf("event route %q declares Filter more than once", route.RouteID))
			continue
		}
		if err := checkMessageFilter(route.filter); err != nil {
			r.errs = append(r.errs, fmt.Errorf("event route %q: %w", route.RouteID, err))
			continue
		}
		route.rules = slices.Clone(route.rules)
		r.add(route)
	}
}

// add reserves the route ID and records a valid event declaration.
func (r *eventRegistry) add(route eventRoute) {
	routeID := route.RouteID
	switch {
	case routeID == "":
		r.errs = append(r.errs, fmt.Errorf("event route is missing route_id"))
		return
	case strings.HasPrefix(routeID, commandRoutePrefix):
		r.errs = append(r.errs, fmt.Errorf("event route %q uses reserved %s prefix", routeID, commandRoutePrefix))
		return
	case r.seen[routeID]:
		r.errs = append(r.errs, fmt.Errorf("route %q registered twice; use .ID to distinguish routes", routeID))
		return
	case route.invoke == nil:
		r.errs = append(r.errs, fmt.Errorf("handler for event route %q is nil", routeID))
		return
	}
	if err := route.EventType.Check(); err != nil {
		r.errs = append(r.errs, fmt.Errorf("event route %q: %w", routeID, err))
		return
	}
	if r.seen == nil {
		r.seen = make(map[string]bool)
	}
	r.seen[routeID] = true
	r.events = append(r.events, route)
}

// commandRouteID selects the explicit ID or derives it from the command path.
func commandRouteID(command command) string {
	if command.routeID != "" {
		return command.routeID
	}
	return commandRoutePrefix + strings.Join(command.Path, ".")
}

// OnMessage starts a new-message route, with optional Core filtering.
//
// Read the payload of each new message that reaches event dispatch.
//
//	p.OnMessage().Handle(func(c *sdk.MessageContext, e *message.CreatedPayload) error {
//		c.Logger().Debug("received message", "segments", len(e.Chain))
//		return nil
//	})
//
// Have Core deliver only messages addressed to the bot to this route.
//
//	p.OnMessage().ID("addressed").Filter(event.MessageFilter{ToMe: true}).
//		Handle(func(c *sdk.MessageContext) error {
//			return c.Reply("How can I help?")
//		})
//
// Select private chats in Core and skip consumed commands in the plugin.
//
//	p.OnMessage().ID("private-chat").
//		Filter(event.MessageFilter{ChatTypes: []message.ChatType{message.ChatPrivate}}).
//		Rule(rule.NotCommand()).Handle(func(c *sdk.MessageContext) error {
//			return c.Reply("Thanks for your message.")
//		})
//
// The default route ID is message.created. Use ID for additional routes.
//
// See [Handle every message].
//
// [Handle every message]: https://alonabot.github.io/en/docs/advanced/matching#handle-every-message
func (p *Plugin) OnMessage() *MessageBuilder {
	return newMessageEventBuilder[*MessageContext](p.scope.on("", event.MessageCreated))
}

// OnMessage starts a new-message route in the subplugin's configuration scope.
//
//	sub.OnMessage().Handle(func(c *sdk.MessageContext) error { return c.Reply("Hello!") })
//
// See [Plugin.OnMessage] for more examples.
func (s *SubPlugin) OnMessage() *MessageBuilder {
	return newMessageEventBuilder[*MessageContext](s.scope.on("", event.MessageCreated))
}

// OnAccount starts a route for an account event. Account events have no actor,
// so the route takes no permission. The callback runs within the current call
// and cannot continue; send to a chat with [AccountContext.SendTo].
//
// Record the instance when an account goes online.
//
//	p.OnAccount(event.BotOnline).Handle(func(c *sdk.AccountContext) error {
//		c.Logger().Info("account is online", "instance", c.Instance())
//		return nil
//	})
//
// Use the typed payload to pass login metadata to your account audit handler.
//
//	p.OnAccount(event.BotOnline).ID("login-metadata").
//		Handle(func(c *sdk.AccountContext, e *message.BotOnlinePayload) error {
//			c.Logger().Info("The bot is online.", "account", e.AccountID)
//			return nil
//		})
//
// See [Other events].
//
// [Other events]: https://alonabot.github.io/en/docs/advanced/matching#other-events
func (p *Plugin) OnAccount[P any](event accountSubscriber[P]) *accountEventBuilder[P] {
	return newAccountEventBuilder[P](p.scope.on("", event))
}

// OnAccount starts an account event route in the subplugin's configuration scope.
//
//	sub.OnAccount(event.BotOffline).Handle(func(c *sdk.AccountContext) error {
//		c.Logger().Info("The bot is offline.", "instance", c.Instance())
//		return nil
//	})
//
// See [Plugin.OnAccount] for more examples.
func (s *SubPlugin) OnAccount[P any](event accountSubscriber[P]) *accountEventBuilder[P] {
	return newAccountEventBuilder[P](s.scope.on("", event))
}
