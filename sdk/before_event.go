package sdk

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/sdk/event"
	"github.com/AlonaBot/AlonaBot/sdk/internal/convert"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

// interceptedEvent carries the payload and callback shape supported by the event.
type interceptedEvent[P, R, O, A any] interface {
	event.Type
	Intercept() (P, R, O, A)
}

// beforeEventCallback intersects the event's allowed shape with signatures that use its actual payload.
// The second set excludes inactive shapes even when their marker type is inferred.
type beforeEventCallback[P, R, O, A any] interface {
	~func(*BeforeEventContext, R) (R, error) | ~func(*BeforeEventContext, O) error |
		~func(*AccountBeforeEventContext, A) (A, error)
	~func(*BeforeEventContext, P) (P, error) | ~func(*BeforeEventContext, P) error |
		~func(*AccountBeforeEventContext, P) (P, error)
}

// BeforeEvent starts an incoming event hook with the callback shape for that event.
//
// Rewrite an incoming message before other routes read it.
//
//	p.BeforeEvent(event.MessageCreated).Handle(func(c *sdk.BeforeEventContext, e *message.CreatedPayload) (*message.CreatedPayload, error) {
//		if strings.HasPrefix(e.Chain.Text(), "internal:") {
//			clean := *e
//			clean.Chain = message.Chain{message.Text("[redacted]")}
//			return &clean, nil
//		}
//		return nil, nil
//	})
//
// Observe an event that has no rewrite callback.
//
//	p.BeforeEvent(event.MessageDeleted).Handle(func(c *sdk.BeforeEventContext, e *message.DeletedPayload) error {
//		slog.Info("messages deleted", "count", len(e.PlatformMessageIDs))
//		return nil
//	})
//
// Use the account context to stop a login event before account routes run.
//
//	p.BeforeEvent(event.BotOnline).Handle(func(c *sdk.AccountBeforeEventContext, e *message.BotOnlinePayload) (*message.BotOnlinePayload, error) {
//		if e.AccountID == "maintenance" {
//			c.StopPropagation()
//		}
//		return nil, nil
//	})
//
// See [Before processing].
//
// [Before processing]: https://alonabot.github.io/en/docs/advanced/hooks#before-processing-beforeevent
func (p *Plugin) BeforeEvent[P, R, O, A any](event interceptedEvent[P, R, O, A]) *beforeEventBuilder[P, R, O, A] {
	return &beforeEventBuilder[P, R, O, A]{route: p.scope.addHook("", pb.HookPhase_HOOK_PHASE_PRE_EVENT, event)}
}

// BeforeEvent starts an incoming event hook in the subplugin's configuration scope.
//
//	sub.BeforeEvent(event.BotOnline).Handle(func(c *sdk.AccountBeforeEventContext, e *message.BotOnlinePayload) (*message.BotOnlinePayload, error) {
//		clean := *e
//		clean.AccountDisplayName = strings.TrimSpace(e.AccountDisplayName)
//		return &clean, nil
//	})
//
// See [Plugin.BeforeEvent] for more examples.
func (s *SubPlugin) BeforeEvent[P, R, O, A any](event interceptedEvent[P, R, O, A]) *beforeEventBuilder[P, R, O, A] {
	return &beforeEventBuilder[P, R, O, A]{route: s.scope.addHook("", pb.HookPhase_HOOK_PHASE_PRE_EVENT, event)}
}

// beforeEventBuilder registers a typed incoming event hook.
type beforeEventBuilder[P, R, O, A any] struct{ route *hookRoute }

// ID sets a stable hook ID. An empty or duplicate ID fails registration.
//
//	p.BeforeEvent(event.MessageCreated).ID("redact").
//		Handle(func(c *sdk.BeforeEventContext, e *message.CreatedPayload) (*message.CreatedPayload, error) {
//			clean := *e
//			clean.Chain = message.Chain{message.Text("[redacted]")}
//			return &clean, nil
//		})
func (b *beforeEventBuilder[P, R, O, A]) ID(routeID string) *beforeEventBuilder[P, R, O, A] {
	b.route.touch()
	b.route.id, b.route.idSet = routeID, true
	return b
}

// Priority sets hook order. Lower values run first.
//
//	p.BeforeEvent(event.MessageCreated).Priority(-1).
//		Handle(func(c *sdk.BeforeEventContext, e *message.CreatedPayload) (*message.CreatedPayload, error) {
//			clean := *e
//			clean.Chain = message.Chain{message.Text("[redacted]")}
//			return &clean, nil
//		})
func (b *beforeEventBuilder[P, R, O, A]) Priority(priority int32) *beforeEventBuilder[P, R, O, A] {
	b.route.touch()
	b.route.priority = priority
	return b
}

// Handle sets the hook for this event. A nil replacement preserves the current payload.
//
//	p.BeforeEvent(event.MessageCreated).Handle(func(c *sdk.BeforeEventContext, e *message.CreatedPayload) (*message.CreatedPayload, error) {
//		if e.Chain.Text() == "ignore" {
//			c.StopPropagation()
//		}
//		return nil, nil
//	})
//
// A handler error interrupts dispatch. Registration requires exactly one non-nil handler.
func (b *beforeEventBuilder[P, R, O, A]) Handle[H beforeEventCallback[P, R, O, A]](h H) {
	b.route.scope.plugin.checkRegistration()
	b.route.handles++
	b.route.preEvent = nil
	handler := reflect.ValueOf(h)
	if handler.IsNil() {
		return
	}

	decl := b.route.event
	switch signature := handler.Type(); {
	case signature.NumOut() == 1:
		observe := handler.Convert(reflect.TypeFor[func(*BeforeEventContext, P) error]()).Interface().(func(*BeforeEventContext, P) error)
		b.route.preEvent = func(c *invocation) (*pb.EventPayload, error) {
			payload, err := beforeEventPayload[P](c, decl)
			if err != nil {
				return nil, err
			}
			return nil, observe(c.beforeEventView(), payload)
		}
	case signature.In(0) == reflect.TypeFor[*AccountBeforeEventContext]():
		rewrite := handler.Convert(reflect.TypeFor[func(*AccountBeforeEventContext, P) (P, error)]()).Interface().(func(*AccountBeforeEventContext, P) (P, error))
		b.route.preEvent = bindBeforeEventRewrite(decl, (*invocation).accountBeforeEventView, rewrite)
	default:
		rewrite := handler.Convert(reflect.TypeFor[func(*BeforeEventContext, P) (P, error)]()).Interface().(func(*BeforeEventContext, P) (P, error))
		b.route.preEvent = bindBeforeEventRewrite(decl, (*invocation).beforeEventView, rewrite)
	}
}

// beforeEventView exposes conversation operations and the current payload before routing.
func (c *invocation) beforeEventView() *BeforeEventContext {
	return &BeforeEventContext{c.eventView(), incomingMessage{incomingText{c}}}
}

// accountBeforeEventView exposes the account and propagation control without a conversation.
func (c *invocation) accountBeforeEventView() *AccountBeforeEventContext {
	return &AccountBeforeEventContext{c.accountView()}
}

// beforeEventPayload validates standard payloads and decodes declared extension payloads.
func beforeEventPayload[P any](c *invocation, decl event.Type) (payload P, err error) {
	incoming := c.Event().Payload
	if !decl.IsAdapter() {
		if !matchesStandardPayload(incoming, decl) {
			return payload, errors.New("before-event payload type mismatch")
		}
		return any(incoming).(P), nil
	}

	raw, ok := incoming.(*message.AdapterEventPayload)
	if !ok || raw.Version != decl.Version() {
		return payload, fmt.Errorf("adapter event payload does not match registered version %d", decl.Version())
	}
	payload, err = decodeAdapterPayload[P](decl, raw.PayloadJSON)
	if err != nil {
		return payload, fmt.Errorf("decode adapter event payload: %w", err)
	}
	return payload, nil
}

// bindBeforeEventRewrite encodes a successful non-nil replacement for the registered event.
func bindBeforeEventRewrite[C, P any](decl event.Type, view func(*invocation) C, handler func(C, P) (P, error)) func(*invocation) (*pb.EventPayload, error) {
	return func(c *invocation) (*pb.EventPayload, error) {
		payload, err := beforeEventPayload[P](c, decl)
		if err != nil {
			return nil, err
		}

		replacement, err := handler(view(c), payload)
		if err != nil || reflect.ValueOf(replacement).IsNil() {
			return nil, err
		}

		// Extension callbacks return the declared Go payload, not the wire envelope.
		var rewritten message.Payload
		if decl.IsAdapter() {
			encoded, err := json.Marshal(replacement)
			if err != nil {
				return nil, fmt.Errorf("encode adapter event payload: %w", err)
			}
			rewritten = &message.AdapterEventPayload{Version: decl.Version(), PayloadJSON: string(encoded)}
		} else {
			rewritten = any(replacement).(message.Payload)
		}

		event, err := convert.EventToProto(&message.Event{Type: decl.Name(), Session: c.Session(), ChatType: c.ChatType(), AdapterID: c.event.GetAdapterId(), AdapterInstanceID: c.event.GetAdapterInstanceId(), AccountID: c.event.GetAccountId(), Payload: rewritten})
		if err != nil {
			return nil, err
		}
		if edited := event.GetEventPayload().GetMessageEdited(); edited != nil {
			// Preserve the legacy wire field outside the SDK payload.
			edited.OldChain = c.event.GetEventPayload().GetMessageEdited().GetOldChain()
		}
		return event.EventPayload, nil
	}
}
