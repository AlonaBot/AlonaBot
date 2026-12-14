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

// preEventCallback intersects the event's allowed shape with signatures that use its actual payload.
// The second set excludes inactive shapes even when their marker type is inferred.
type preEventCallback[P, R, O, A any] interface {
	~func(*PreEventContext, R) (R, error) | ~func(*PreEventContext, O) error |
		~func(*AccountPreEventContext, A) (A, error)
	~func(*PreEventContext, P) (P, error) | ~func(*PreEventContext, P) error |
		~func(*AccountPreEventContext, P) (P, error)
}

// PreEvent starts an incoming event hook with the callback shape for that event.
//
// Rewrite an incoming message before other routes read it.
//
//	p.PreEvent(event.MessageCreated).Handle(func(c *sdk.PreEventContext, e *message.CreatedPayload) (*message.CreatedPayload, error) {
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
//	p.PreEvent(event.MessageDeleted).Handle(func(c *sdk.PreEventContext, e *message.DeletedPayload) error {
//		c.Logger().Info("messages deleted", "count", len(e.PlatformMessageIDs))
//		return nil
//	})
//
// Use the account context to stop a login event before account routes run.
//
//	p.PreEvent(event.BotOnline).Handle(func(c *sdk.AccountPreEventContext, e *message.BotOnlinePayload) (*message.BotOnlinePayload, error) {
//		if e.AccountID == "maintenance" {
//			c.StopPropagation()
//		}
//		return nil, nil
//	})
//
// See [Before processing].
//
// [Before processing]: https://alonabot.github.io/en/docs/advanced/hooks#before-processing-preevent
func (p *Plugin) PreEvent[P, R, O, A any](event interceptedEvent[P, R, O, A]) *PreEventBuilder[P, R, O, A] {
	return &PreEventBuilder[P, R, O, A]{route: p.scope.addHook("", pb.HookPhase_HOOK_PHASE_PRE_EVENT, event)}
}

// PreEvent starts an incoming event hook in the subplugin's configuration scope.
//
//	sub.PreEvent(event.BotOnline).Handle(func(c *sdk.AccountPreEventContext, e *message.BotOnlinePayload) (*message.BotOnlinePayload, error) {
//		clean := *e
//		clean.AccountDisplayName = strings.TrimSpace(e.AccountDisplayName)
//		return &clean, nil
//	})
//
// See [Plugin.PreEvent] for more examples.
func (s *SubPlugin) PreEvent[P, R, O, A any](event interceptedEvent[P, R, O, A]) *PreEventBuilder[P, R, O, A] {
	return &PreEventBuilder[P, R, O, A]{route: s.scope.addHook("", pb.HookPhase_HOOK_PHASE_PRE_EVENT, event)}
}

// PreEventBuilder registers a typed incoming event hook.
type PreEventBuilder[P, R, O, A any] struct{ route *hookRoute }

// ID sets a stable hook ID. An empty or duplicate ID fails registration.
//
//	p.PreEvent(event.MessageCreated).ID("redact").
//		Handle(func(c *sdk.PreEventContext, e *message.CreatedPayload) (*message.CreatedPayload, error) {
//			clean := *e
//			clean.Chain = message.Chain{message.Text("[redacted]")}
//			return &clean, nil
//		})
func (b *PreEventBuilder[P, R, O, A]) ID(routeID string) *PreEventBuilder[P, R, O, A] {
	b.route.touch()
	b.route.id, b.route.idSet = routeID, true
	return b
}

// Priority sets hook order. Lower values run first.
//
//	p.PreEvent(event.MessageCreated).Priority(-1).
//		Handle(func(c *sdk.PreEventContext, e *message.CreatedPayload) (*message.CreatedPayload, error) {
//			clean := *e
//			clean.Chain = message.Chain{message.Text("[redacted]")}
//			return &clean, nil
//		})
func (b *PreEventBuilder[P, R, O, A]) Priority(priority int32) *PreEventBuilder[P, R, O, A] {
	b.route.touch()
	b.route.priority = priority
	return b
}

// Handle sets the hook for this event. A nil replacement preserves the current payload.
//
//	p.PreEvent(event.MessageCreated).Handle(func(c *sdk.PreEventContext, e *message.CreatedPayload) (*message.CreatedPayload, error) {
//		if e.Chain.Text() == "ignore" {
//			c.StopPropagation()
//		}
//		return nil, nil
//	})
//
// A handler error interrupts dispatch. Registration requires exactly one non-nil handler.
func (b *PreEventBuilder[P, R, O, A]) Handle[H preEventCallback[P, R, O, A]](h H) {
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
		observe := handler.Convert(reflect.TypeFor[func(*PreEventContext, P) error]()).Interface().(func(*PreEventContext, P) error)
		b.route.preEvent = func(c *invocation) (*pb.EventPayload, error) {
			payload, err := preEventPayload[P](c, decl)
			if err != nil {
				return nil, err
			}
			return nil, observe(c.preEventView(), payload)
		}
	case signature.In(0) == reflect.TypeFor[*AccountPreEventContext]():
		rewrite := handler.Convert(reflect.TypeFor[func(*AccountPreEventContext, P) (P, error)]()).Interface().(func(*AccountPreEventContext, P) (P, error))
		b.route.preEvent = bindPreEventRewrite(decl, (*invocation).accountPreEventView, rewrite)
	default:
		rewrite := handler.Convert(reflect.TypeFor[func(*PreEventContext, P) (P, error)]()).Interface().(func(*PreEventContext, P) (P, error))
		b.route.preEvent = bindPreEventRewrite(decl, (*invocation).preEventView, rewrite)
	}
}

// preEventView exposes conversation operations and the current payload before routing.
func (c *invocation) preEventView() *PreEventContext {
	return &PreEventContext{c.eventView(), incomingMessage{incomingText{c}}}
}

// accountPreEventView exposes the account and propagation control without a conversation.
func (c *invocation) accountPreEventView() *AccountPreEventContext {
	return &AccountPreEventContext{c.accountView()}
}

// preEventPayload validates standard payloads and decodes declared extension payloads.
func preEventPayload[P any](c *invocation, decl event.Type) (payload P, err error) {
	incoming := c.Event().Payload
	if !decl.IsAdapter() {
		if !matchesStandardPayload(incoming, decl) {
			return payload, errors.New("pre-event payload type mismatch")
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

// bindPreEventRewrite encodes a successful non-nil replacement for the registered event.
func bindPreEventRewrite[C, P any](decl event.Type, view func(*invocation) C, handler func(C, P) (P, error)) func(*invocation) (*pb.EventPayload, error) {
	return func(c *invocation) (*pb.EventPayload, error) {
		payload, err := preEventPayload[P](c, decl)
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
