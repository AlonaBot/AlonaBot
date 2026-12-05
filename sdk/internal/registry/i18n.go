package registry

import (
	"context"
	"fmt"
	"sync"

	"github.com/AlonaBot/AlonaBot/contracts/i18n"
)

// FormatTranslation 按调用语言与组件快照格式化文案，并保留参数诊断与缺键回退。
func FormatTranslation(ctx context.Context, catalog *i18n.Catalog, defaultLocale string, warned *sync.Map, actorLocale, key string, args []any) string {
	// 1. 只格式化成对参数；诊断中仅保留名字或位置。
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

	// 2. LoadOrStore 保证并发调用同一问题时只产生一条日志。
	for _, problem := range problems {
		if _, loaded := warned.LoadOrStore([2]string{key, problem}, struct{}{}); !loaded {
			Logger(ctx).WarnContext(ctx, fmt.Sprintf("Failed to translate message key %s: %s", key, problem), "key", key, "problem", problem)
		}
	}
	return text
}
