// Package i18n 读取组件翻译快照并格式化本地文案。
package i18n

import (
	"context"

	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
)

// T 从 Core 默认语言开始选择文案，args 为交替的名字和值；无需业务 RPC 就绪。
func T(ctx context.Context, key string, args ...any) string {
	return registry.Translate(ctx, key, args...)
}
