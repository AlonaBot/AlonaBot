package sdk

import (
	"github.com/AlonaBot/AlonaBot/sdk/event"
	"github.com/AlonaBot/AlonaBot/sdk/message"
	"github.com/AlonaBot/AlonaBot/sdk/permission"
)

const buttonRoutePrefix = "button."

// buttonRegistration exposes the shared event settings that apply to single-route clicks.
type buttonRegistration struct{ state *eventBuilder }

// Permission sets the permissions accepted by this button route.
func (b buttonRegistration) Permission(p permission.Permission) {
	b.state.touch()
	b.state.route.permission = p
}

// Rule appends checks in their registration order.
func (b buttonRegistration) Rule(rules ...Rule) {
	b.state.touch()
	b.state.route.rules = append(b.state.route.rules, rules...)
}

// Continue defers the button callback to a separate continuation.
func (b buttonRegistration) Continue() { b.state.continueRoute() }

// buttonBuilder registers a button action and binds its ordinary or continuation callback.
func (r *pluginScope) buttonBuilder(name string, version uint32) (any, func(func(string) (any, error), func(*ButtonContext, any) error), func(func(string) (any, error), func(*ContinuationContext, any) error)) {
	state := r.on(buttonRoutePrefix+name, event.ButtonClicked)
	state.route.actionID, state.route.actionVersion = name, version
	state.button = true

	set := func(decode func(string) (any, error), handle func(*ButtonContext, any) error) {
		bindButtonHandler(state, decode, handle, false, (*invocation).buttonView)
	}
	setContinuation := func(decode func(string) (any, error), handle func(*ContinuationContext, any) error) {
		bindButtonHandler(state, decode, handle, true, (*invocation).continuationView)
	}

	return buttonRegistration{state}, set, setContinuation
}

// buttonView exposes the conversation and continuation without propagation control.
func (c *invocation) buttonView() *ButtonContext {
	return &ButtonContext{continuableEventContext{c.eventView()}}
}

// bindButtonHandler checks the signed click payload before handing the decoded value to the button callback.
func bindButtonHandler[C any](state *eventBuilder, decode func(string) (any, error), handle func(C, any) error, continuation bool, view func(*invocation) C) {
	var invoke func(*invocation, string) error
	if handle != nil {
		invoke = func(c *invocation, routeID string) error {
			button, ok := c.Event().Payload.(*message.ButtonClickedPayload)
			if !ok || button == nil {
				return logEventPayloadMismatch(c)
			}
			decoded, err := decode(button.Value)
			if err != nil {
				c.Logger().Warn("decode button value", "route_id", routeID, "error", err)
				return nil
			}
			return handle(view(c), decoded)
		}
	}
	state.handle(invoke, continuation)
}
