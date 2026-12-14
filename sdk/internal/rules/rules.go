// Package rules implements conditions shared by the SDK, rule and visible packages.
package rules

import (
	"fmt"
	"slices"

	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	"github.com/AlonaBot/AlonaBot/sdk/message"
	"github.com/AlonaBot/AlonaBot/sdk/permission"
)

// Any tries rules in order and stops at the first match or error. No rules means no match. A nil rule yields a nil combination for registration to reject.
func Any[R ~func(C) (bool, error), C any](rules ...R) R {
	if Check(rules) != nil {
		return nil
	}

	rules = slices.Clone(rules)
	return func(c C) (bool, error) {
		for _, rule := range rules {
			matched, err := rule(c)
			if err != nil || matched {
				return matched, err
			}
		}
		return false, nil
	}
}

// All stops at the first mismatch or error. An empty list matches; a nil rule yields nil.
func All[R ~func(C) (bool, error), C any](rules ...R) R {
	if Check(rules) != nil {
		return nil
	}

	rules = slices.Clone(rules)
	return func(c C) (bool, error) {
		for _, rule := range rules {
			matched, err := rule(c)
			if err != nil || !matched {
				return matched, err
			}
		}
		return true, nil
	}
}

// Private matches private chats.
func Private[C interface{ IsPrivate() bool }]() func(C) (bool, error) {
	return func(c C) (bool, error) { return c.IsPrivate(), nil }
}

// Group matches group chats.
func Group[C interface{ IsGroup() bool }]() func(C) (bool, error) {
	return func(c C) (bool, error) { return c.IsGroup(), nil }
}

// Has matches callers who satisfy p.
func Has[C interface {
	Has(permission.Permission) bool
}](p permission.Permission) func(C) (bool, error) {
	return func(c C) (bool, error) { return c.Has(p), nil }
}

// AdapterIDs copies valid IDs and reports whether every ID passed validation.
func AdapterIDs(ids []string) ([]string, bool) {
	for _, id := range ids {
		if manifest.CheckAdapterID(id) != nil {
			return nil, false
		}
	}
	return slices.Clone(ids), true
}

// FromAdapterIDs matches a listed adapter and returns nil for invalid IDs.
func FromAdapterIDs[C interface{ AdapterID() string }](ids ...string) func(C) (bool, error) {
	ids, ok := AdapterIDs(ids)
	if !ok {
		return nil
	}
	return func(c C) (bool, error) { return slices.Contains(ids, c.AdapterID()), nil }
}

// ToMe matches an addressed new message. The caller supplies the event name used by its SDK entry point.
func ToMe[C interface{ Event() *message.Event }](messageCreated func() string) func(C) (bool, error) {
	return func(c C) (bool, error) {
		incoming := c.Event()
		if incoming == nil || incoming.Type != messageCreated() {
			return false, nil
		}

		payload, ok := incoming.Payload.(*message.CreatedPayload)
		return ok && payload != nil && payload.ToMe, nil
	}
}

// NotCommand matches a message that Core's command routing has not consumed.
func NotCommand[C interface{ CommandConsumed() bool }]() func(C) (bool, error) {
	return func(c C) (bool, error) { return !c.CommandConsumed(), nil }
}

// Check reports the position of the first nil rule in the registration.
func Check[R ~func(C) (bool, error), C any](rules []R) error {
	for i, rule := range rules {
		if rule == nil {
			return fmt.Errorf("rule %d is nil", i+1)
		}
	}
	return nil
}
