// Package rules implements conditions shared by the root SDK and the rule package.
package rules

import (
	"fmt"
	"slices"

	"github.com/AlonaBot/AlonaBot/sdk/message"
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
