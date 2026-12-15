package registry

import (
	"context"
	"fmt"
	"sync"

	"github.com/AlonaBot/AlonaBot/contracts/i18n"
)

// FormatTranslation formats a component message using the actor and default
// locales. It returns key when the catalog or key is missing, uses source text
// when the selected locale lacks a translation, and leaves a placeholder such
// as {name} intact when its argument is absent. It logs each problem once per
// key in the supplied warned map.
func FormatTranslation(ctx context.Context, catalog *i18n.Catalog, defaultLocale string, warned *sync.Map, actorLocale, key string, args []any) string {
	// 1. Collect named argument pairs and describe invalid arguments without including their values.
	var problems []string
	if len(args)%2 != 0 {
		problems = append(problems, "translation arguments must contain name/value pairs")
	}
	values := make(map[string]string, len(args)/2)
	for i := 0; i+1 < len(args); i += 2 {
		name, ok := args[i].(string)
		if !ok {
			problems = append(problems, fmt.Sprintf("translation argument name at index %d must be a string", i))
			continue
		}
		values[name] = fmt.Sprint(args[i+1])
	}
	text := key
	if catalog == nil {
		problems = append(problems, "plugin has no message catalog")
	} else {
		var catalogProblems []string
		text, catalogProblems = catalog.Text([]string{actorLocale, defaultLocale}, key, values)
		problems = append(problems, catalogProblems...)
	}

	// 2. Use LoadOrStore so concurrent calls log each problem for a key only once.
	for _, problem := range problems {
		if _, loaded := warned.LoadOrStore([2]string{key, problem}, struct{}{}); !loaded {
			Logger(ctx).Warn(fmt.Sprintf("Failed to translate message key %s: %s", key, problem), "key", key, "problem", problem)
		}
	}
	return text
}

// Translations keeps the catalog and warning history for one Session.
type Translations struct {
	Messages      *i18n.Catalog
	DefaultLocale string   // Core's default locale for this Session
	warned        sync.Map // deduplicates warnings by translation key and problem
}

// Translate formats a translation without an actor locale.
func Translate(ctx context.Context, key string, args ...any) string {
	return TranslateLocale(ctx, "", key, args)
}

// TranslateLocale formats using the owning component's catalog, or returns key if no catalog is available.
func TranslateLocale(ctx context.Context, actorLocale, key string, args []any) string {
	// 1. Use the owning component's catalog and default locale when available.
	session := &Translations{}
	if runtime := componentFor(ctx); runtime != nil {
		if snapshot := runtime.Translations.Load(); snapshot != nil {
			session = snapshot
		}
	}

	// 2. Resolve the translation in locale order and log each formatting problem once per Session.
	return FormatTranslation(ctx, session.Messages, session.DefaultLocale, &session.warned, actorLocale, key, args)
}
