package sdk

import (
	"errors"
	"fmt"
	"strings"

	"github.com/AlonaBot/AlonaBot/contracts/i18n"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
)

// collectI18n loads the bound translation catalog into the registration snapshot.
func collectI18n(root *Plugin, reg *registration) error {
	catalog, problems := i18n.Parse(root.binding.Resources.I18n)
	var errs []error
	for _, problem := range problems {
		errs = append(errs, fmt.Errorf("%s:%s: %s", problem.File, problem.Key, problem.Message))
	}
	if len(problems) != 0 {
		return errors.Join(errs...)
	}
	reg.messages = catalog
	commands := make(map[string]string)
	for _, command := range reg.Commands {
		if command.spec.GetMatch() == pb.CommandMatch_COMMAND_MATCH_PATH {
			commands[strings.Join(command.Path, " ")] = command.spec.GetDescription()
		}
		if command.spec.GetUsageMode() == pb.UsageMode_USAGE_MODE_CUSTOM && (catalog == nil || !catalog.Has(command.spec.GetUsageKey())) {
			errs = append(errs, fmt.Errorf("route %q uses unknown usage key %q", commandRouteID(command), command.spec.GetUsageKey()))
		}
	}
	if catalog != nil {
		for _, problem := range catalog.CheckCommands(commands) {
			errs = append(errs, fmt.Errorf("%s:%s: %s", problem.File, problem.Key, problem.Message))
		}
	}
	return errors.Join(errs...)
}

// T formats a translation using the actor's locale, Core's default locale and en-US in that order.
// Arguments alternate between name strings and values formatted with fmt.Sprint.
// A translation snapshot deduplicates warnings.
func (c *invocation) T(key string, args ...any) string {
	actor := c.actor
	if c.event != nil {
		actor = c.event.GetActor()
	}
	return registry.TranslateLocale(c.ctx, actor.GetLocale(), key, args)
}
