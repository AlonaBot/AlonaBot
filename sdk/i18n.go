package sdk

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/AlonaBot/AlonaBot/contracts/i18n"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	i18napi "github.com/AlonaBot/AlonaBot/sdk/i18n"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
)

type translationSession struct {
	messages      *i18n.Catalog
	defaultLocale string   // Bootstrap 的快照；下一次启动重新下发。
	warned        sync.Map // [2]string{key, problem}；同一 Session 内并发去重。
}

// collectI18n 解析本次绑定的翻译目录，向登记结果发布只读视图。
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

// T 按本次调用 Actor 的语言、Core 默认语言、en-US 格式化文案。
// args 为交替的字符串名字与值，值经 fmt.Sprint 格式化；问题在 Session 内去重后记 WARN。
func (c *invocation) T(key string, args ...any) string {
	actor := c.actor
	if c.event != nil {
		actor = c.event.GetActor()
	}
	return translate(c.ctx, actor.GetLocale(), key, args)
}

// T 从 Core 默认语言开始选择文案，供没有 Actor 的后台调用使用。
// args 为交替的字符串名字与值；格式化在本地完成，无需业务 RPC 就绪。
//
// Deprecated: 使用 i18n.T。
func T(ctx context.Context, key string, args ...any) string { return i18napi.T(ctx, key, args...) }

// translateDefault 按 Core 默认语言选择文案，供未指定 Actor 语言的入口调用。
func translateDefault(ctx context.Context, key string, args ...any) string {
	return translate(ctx, "", key, args)
}

// translate 用所属组件的翻译快照格式化文案；没有文案目录时回退到键名。
func translate(ctx context.Context, actorLocale, key string, args []any) string {
	// 1. 只读取所属组件的快照；缺失归属时保留键名并报告诊断。
	session := &translationSession{}
	if runtime := componentFor(ctx); runtime != nil {
		if snapshot := runtime.translations.Load(); snapshot != nil {
			session = snapshot
		}
	}

	// 2. 按 Actor 和 Core 默认语言的顺序查找文案，并由组件快照去重诊断。
	return registry.FormatTranslation(ctx, session.messages, session.defaultLocale, &session.warned, actorLocale, key, args)
}
