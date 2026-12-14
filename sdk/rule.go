package sdk

import (
	"github.com/AlonaBot/AlonaBot/sdk/internal/rules"
)

// Rule runs in the plugin process to decide whether a Handler should run.
// It reads the invocation through RuleContext and should have no side effects.
// Rules do not affect command.List. Use AvailableWhen to hide a command from the list.
//
// See [Custom rules].
//
// [Custom rules]: https://alonabot.github.io/en/docs/advanced/permissions#custom-rules
type Rule func(*RuleContext) (bool, error)

// checkRules rejects nil rules and reports the position of the first one.
func checkRules(values []Rule) error { return rules.Check(values) }
