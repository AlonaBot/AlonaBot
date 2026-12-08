package sdk

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/AlonaBot/AlonaBot/contracts/i18n"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
)

type translationSession struct {
	messages      *i18n.Catalog
	defaultLocale string   // Core's default locale for this Session
	warned        sync.Map // deduplicates warnings by translation key and problem
}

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
	return translate(c.ctx, actor.GetLocale(), key, args)
}

// translateDefault formats a translation without an actor locale.
func translateDefault(ctx context.Context, key string, args ...any) string {
	return translate(ctx, "", key, args)
}

// translate formats using the owning component's catalog, or returns key if no catalog is available.
func translate(ctx context.Context, actorLocale, key string, args []any) string {
	// 1. Use the owning component's catalog and default locale when available.
	session := &translationSession{}
	if runtime := componentFor(ctx); runtime != nil {
		if snapshot := runtime.translations.Load(); snapshot != nil {
			session = snapshot
		}
	}

	// 2. Resolve the translation in locale order and log each formatting problem once per Session.
	return registry.FormatTranslation(ctx, session.messages, session.defaultLocale, &session.warned, actorLocale, key, args)
}
