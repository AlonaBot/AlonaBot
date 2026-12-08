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
			Logger(ctx).WarnContext(ctx, fmt.Sprintf("Failed to translate message key %s: %s", key, problem), "key", key, "problem", problem)
		}
	}
	return text
}
