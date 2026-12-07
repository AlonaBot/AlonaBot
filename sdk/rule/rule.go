// Package rule builds and combines Handler conditions that run in the plugin process.
// For Core-side new-message filtering, use [sdk.MessageBuilder.Filter].
package rule

import (
	"slices"

	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	"github.com/AlonaBot/AlonaBot/sdk"
	"github.com/AlonaBot/AlonaBot/sdk/adapter"
	"github.com/AlonaBot/AlonaBot/sdk/event"
	"github.com/AlonaBot/AlonaBot/sdk/internal/rules"
)

// Any returns a rule that stops at the first matching rule or error.
//
//	p.OnMessage().Rule(rule.Any(rule.ToMe(), rule.FromAdapterIDs("telegram"))).Handle(reply)
//
// An empty list never matches. Registration rejects a combination containing a nil rule.
func Any(values ...sdk.Rule) sdk.Rule { return rules.Any(values...) }

// ToMe matches new messages addressed to this bot.
//
//	p.OnMessage().Rule(rule.ToMe()).Handle(reply)
func ToMe() sdk.Rule {
	return rules.ToMe[*sdk.RuleContext](func() string { return event.MessageCreated.Name() })
}

// NotCommand matches messages that Core's command routing has not consumed.
//
//	p.OnMessage().Rule(rule.NotCommand()).Handle(reply)
func NotCommand() sdk.Rule { return rules.NotCommand[*sdk.RuleContext]() }

// FromAdapters matches any of the Adapter IDs obtained from constructors at rule creation.
//
//	p.OnMessage().Rule(rule.FromAdapters(telegram.New)).Handle(reply)
//
// Each constructor and its Registry method are called once to obtain the ID.
// Go infers I from the return type. Combine constructors for different instance
// types with separate calls and [Any]. Nil constructors, Adapters or registries
// and invalid IDs produce a nil rule. Constructor and Registry panics propagate.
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
//	p.OnMessage().Rule(rule.FromAdapterIDs("telegram", "onebot11")).Handle(reply)
//
// The rule copies ids. An empty list never matches, and registration rejects invalid IDs.
func FromAdapterIDs(ids ...string) sdk.Rule {
	for _, id := range ids {
		if manifest.CheckAdapterID(id) != nil {
			return nil
		}
	}

	ids = slices.Clone(ids)
	return func(c *sdk.RuleContext) (bool, error) {
		event := c.Event()
		return event != nil && slices.Contains(ids, event.AdapterID), nil
	}
}
