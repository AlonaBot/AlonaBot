// Package rule builds and combines Handler conditions that run in the plugin process.
// For Core-side new-message filtering, use [sdk.MessageBuilder.Filter].
//
// See [Rules].
//
// [Rules]: https://alonabot.github.io/en/docs/advanced/permissions#rules
package rule

import (
	"slices"

	"github.com/AlonaBot/AlonaBot/sdk"
	"github.com/AlonaBot/AlonaBot/sdk/adapter"
	"github.com/AlonaBot/AlonaBot/sdk/event"
	"github.com/AlonaBot/AlonaBot/sdk/internal/rules"
)

// Any returns a rule that stops at the first matching rule or error.
//
// Accept messages addressed to the bot or messages from a specific adapter.
//
//	p.OnMessage().Rule(rule.Any(rule.ToMe(), rule.FromAdapterIDs("telegram"))).
//		Handle(func(c *sdk.MessageContext) error {
//			return c.Reply("Hello!")
//		})
//
// Also require that Core did not consume the message as a command.
//
//	source := rule.Any(rule.ToMe(), rule.FromAdapterIDs("telegram"))
//	p.OnMessage().Rule(source, rule.NotCommand()).Handle(func(c *sdk.MessageContext) error {
//		return c.Reply("Hello!")
//	})
//
// Rules run in order. The first match keeps that rule's match values, and the
// first error is returned unchanged. An empty list never matches. Registration
// rejects a combination containing a nil rule.
func Any(values ...sdk.Rule) sdk.Rule { return rules.Any(values...) }

// ToMe matches new messages addressed to this bot.
//
//	p.OnMessage().Rule(rule.ToMe()).Handle(func(c *sdk.MessageContext) error { return c.Reply("Hello!") })
func ToMe() sdk.Rule {
	return rules.ToMe[*sdk.RuleContext](func() string { return event.MessageCreated.Name() })
}

// NotCommand matches messages that Core's command routing has not consumed.
//
//	p.OnMessage().Rule(rule.NotCommand()).Handle(func(c *sdk.MessageContext) error {
//		return c.Reply("Hello!")
//	})
//
// Core reports command consumption to event routes. Command and text routes,
// including Raw, always pass this rule.
func NotCommand() sdk.Rule { return rules.NotCommand[*sdk.RuleContext]() }

// FromAdapters matches any of the Adapter IDs obtained from constructors at rule creation.
//
//	p.OnMessage().Rule(rule.FromAdapters(telegram.New)).Handle(func(c *sdk.MessageContext) error {
//		return c.Reply("Hello!")
//	})
//
// Constructors run in order. A nil constructor, nil adapter interface or nil
// registry returns a nil rule immediately. For each non-nil adapter interface,
// Registry runs once, including when the interface holds a typed nil pointer.
// Constructor and Registry panics propagate. [FromAdapterIDs] validates the
// IDs after collection.
//
// Go infers I from the return type. Combine constructors for different instance
// types with separate calls and [Any].
func FromAdapters[I adapter.Instance](constructors ...func() adapter.Adapter[I]) sdk.Rule {
	ids := make([]string, 0, len(constructors))
	for _, constructor := range constructors {
		if constructor == nil {
			return nil
		}

		instance := constructor()
		if instance == nil {
			return nil
		}
		registration := instance.Registry()
		if registration == nil {
			return nil
		}
		ids = append(ids, registration.AdapterID())
	}

	return FromAdapterIDs(ids...)
}

// FromAdapterIDs returns a rule that matches any of the supplied Adapter IDs.
//
//	p.OnMessage().Rule(rule.FromAdapterIDs("telegram", "onebot11")).Handle(func(c *sdk.MessageContext) error {
//		return c.Reply("Hello!")
//	})
//
// An invalid ID returns a nil rule, which SDK registration rejects. A valid
// rule copies ids, and an empty list never matches.
func FromAdapterIDs(ids ...string) sdk.Rule {
	ids, ok := rules.AdapterIDs(ids)
	if !ok {
		return nil
	}

	return func(c *sdk.RuleContext) (bool, error) {
		event := c.Event()
		return event != nil && slices.Contains(ids, event.AdapterID), nil
	}
}
