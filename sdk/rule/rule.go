// Package rule builds and combines Handler conditions that run in the plugin process.
// For Core-side new-message filtering, use Filter on the route returned by [sdk.Plugin.OnMessage].
//
// See [Rules].
//
// [Rules]: https://alonabot.github.io/en/docs/advanced/permissions#rules
package rule

import (
	"slices"

	"github.com/AlonaBot/AlonaBot/sdk"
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
