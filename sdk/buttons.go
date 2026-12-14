package sdk

import (
	"encoding/json"

	"github.com/AlonaBot/AlonaBot/sdk/button"
	"github.com/AlonaBot/AlonaBot/sdk/event"
	internaldecl "github.com/AlonaBot/AlonaBot/sdk/internal/declaration"
	"github.com/AlonaBot/AlonaBot/sdk/message"
	"github.com/AlonaBot/AlonaBot/sdk/permission"
)

const buttonRoutePrefix = "button."

// buttonView exposes the conversation and continuation without propagation control.
func (c *invocation) buttonView() *ButtonContext {
	return &ButtonContext{continuableEventContext{c.eventView()}}
}

// bindButtonHandler checks the signed click payload before handing the decoded value to the button callback.
func bindButtonHandler[C, T any](state *eventBuilder, handle func(C, T) error, continuation bool, view func(*invocation) C) {
	var invoke func(*invocation, string) error
	if handle != nil {
		invoke = func(c *invocation, routeID string) error {
			button, ok := c.Event().Payload.(*message.ButtonClickedPayload)
			if !ok || button == nil {
				return logEventPayloadMismatch(c)
			}
			var decoded T
			if err := json.Unmarshal([]byte(button.Value), &decoded); err != nil {
				c.Logger().Warn("decode button value", "route_id", routeID, "error", err)
				return nil
			}
			return handle(view(c), decoded)
		}
	}
	state.handle(invoke, continuation)
}

// OnButton starts registering the signed click route for an action.
//
// Decode the signed button value as a ticket ID.
//
//	ticket := button.Button[string]("view-ticket")
//	p.OnButton(ticket).Handle(func(c *sdk.ButtonContext, id string) error {
//		return c.Reply("Ticket " + id)
//	})
//
// Apply the clicker's permissions before running your confirmation handler in a continuation.
//
//	closeTicket := button.Button[string]("close-ticket")
//	p.OnButton(closeTicket).Permission(permission.ChatAdmin).Continue().
//		Handle(func(c *sdk.ContinuationContext, id string) error {
//			return c.Reply("Close ticket " + id + "?")
//		})
//
// See [Register buttons and click handlers].
//
// [Register buttons and click handlers]: https://alonabot.github.io/en/docs/advanced/buttons#register-buttons-and-click-handlers
func (p *Plugin) OnButton[T any](action button.Action[T]) *buttonBuilder[T] {
	return registerButton[T](&p.scope, action)
}

// OnButton starts registering the signed click route for an action.
//
//	action := button.Button[string]("view-note")
//	sub.OnButton(action).Handle(func(c *sdk.ButtonContext, id string) error { return c.Reply(id) })
//
// With no explicit permission, the click route inherits the subplugin's final default at registration.
//
// See [Plugin.OnButton] for more examples.
func (s *SubPlugin) OnButton[T any](action button.Action[T]) *buttonBuilder[T] {
	return registerButton[T](&s.scope, action)
}

// registerButton binds the click route to the action's declared name and version.
func registerButton[T any](scope *pluginScope, action button.Action[T]) *buttonBuilder[T] {
	declaration := internaldecl.Button[T](action)
	name, version := declaration.Name(), declaration.Version()
	state := scope.on(buttonRoutePrefix+name, event.ButtonClicked)
	state.route.actionID, state.route.actionVersion = name, version
	state.buttonGroup = scope.commands
	return &buttonBuilder[T]{state: state}
}

// buttonBuilder collects a typed signed-click callback.
type buttonBuilder[T any] struct{ state *eventBuilder }

// Permission sets the permissions accepted by the click route.
//
//	action := button.Button[string]("view-note")
//	p.OnButton(action).Permission(permission.Admin).Handle(func(c *sdk.ButtonContext, id string) error {
//		return c.Reply(id)
//	})
//
// An explicit [permission.Anyone] clears the inherited requirement.
func (b *buttonBuilder[T]) Permission(required permission.Permission) *buttonBuilder[T] {
	b.state.touch()
	b.state.permission = &required
	return b
}

// Rule appends click checks in registration order.
//
//	action := button.Button[string]("view-note")
//	p.OnButton(action).Rule(func(c *sdk.RuleContext) (bool, error) { return c.IsGroup(), nil }).
//		Handle(func(c *sdk.ButtonContext, id string) error {
//			return c.Reply(id)
//		})
func (b *buttonBuilder[T]) Rule(rules ...Rule) *buttonBuilder[T] {
	b.state.touch()
	b.state.route.rules = append(b.state.route.rules, rules...)
	return b
}

// Continue runs the click callback in a separate continuation.
//
//	action := button.Button[string]("view-note")
//	p.OnButton(action).Continue().Handle(func(c *sdk.ContinuationContext, id string) error {
//		return c.Reply(id)
//	})
func (b *buttonBuilder[T]) Continue() *continuedButtonBuilder[T] {
	b.state.continueRoute()
	return &continuedButtonBuilder[T]{buttonBuilder: b}
}

// Handle binds the signed click's context and decoded value.
//
//	p.OnButton(action).Handle(func(c *sdk.ButtonContext, value string) error { return c.Reply(value) })
//
// Run rejects a nil handler or repeated registrations for the same action.
func (b *buttonBuilder[T]) Handle(h func(*ButtonContext, T) error) {
	bindButtonHandler(b.state, h, false, (*invocation).buttonView)
}

// continuedButtonBuilder binds a typed button callback in a continuation.
type continuedButtonBuilder[T any] struct{ *buttonBuilder[T] }

// Permission sets the permissions checked before starting the continuation.
//
//	action := button.Button[string]("view-note")
//	p.OnButton(action).Continue().Permission(permission.Admin).
//		Handle(func(c *sdk.ContinuationContext, id string) error {
//			return c.Reply(id)
//		})
//
// An explicit [permission.Anyone] clears the inherited requirement.
func (b *continuedButtonBuilder[T]) Permission(required permission.Permission) *continuedButtonBuilder[T] {
	b.buttonBuilder.Permission(required)
	return b
}

// Rule appends checks performed before the continuation starts.
//
//	action := button.Button[string]("view-note")
//	p.OnButton(action).Continue().Rule(func(c *sdk.RuleContext) (bool, error) { return c.IsGroup(), nil }).
//		Handle(func(c *sdk.ContinuationContext, id string) error {
//			return c.Reply(id)
//		})
func (b *continuedButtonBuilder[T]) Rule(rules ...Rule) *continuedButtonBuilder[T] {
	b.buttonBuilder.Rule(rules...)
	return b
}

// Handle binds the continuation context and the decoded button value.
//
//	action := button.Button[string]("view-note")
//	p.OnButton(action).Continue().Handle(func(c *sdk.ContinuationContext, id string) error {
//		return c.Reply(id)
//	})
//
// Run rejects a nil handler or repeated registrations for the same action.
func (b *continuedButtonBuilder[T]) Handle(h func(*ContinuationContext, T) error) {
	bindButtonHandler(b.state, h, true, (*invocation).continuationView)
}

var (
	_ Builder[func(*ButtonContext, int) error]       = (*buttonBuilder[int])(nil)
	_ Builder[func(*ContinuationContext, int) error] = (*continuedButtonBuilder[int])(nil)
)
