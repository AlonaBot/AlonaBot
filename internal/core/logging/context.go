package logging

import (
	"context"
	"log/slog"
	"slices"

	"github.com/AlonaBot/AlonaBot/internal/inproc"
)

// contextHandler 将同进程组件的默认 slog 调用送到已绑定的组件出口。
type contextHandler struct {
	fallback slog.Handler
	bindings []func(slog.Handler) slog.Handler
}

// target 在默认出口与上下文已经绑定的组件出口之间选择。
func (h *contextHandler) target(ctx context.Context) slog.Handler {
	target := inproc.LogHandler(ctx)
	if target == nil {
		return h.fallback
	}
	for _, bind := range h.bindings {
		target = bind(target)
	}
	return target
}

// Enabled 按实际产生日志的来源判断阈值。
func (h *contextHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.target(ctx).Enabled(ctx, level)
}

// Handle 保留上下文与已有属性并写入实际来源出口。
func (h *contextHandler) Handle(ctx context.Context, record slog.Record) error {
	return h.target(ctx).Handle(ctx, record)
}

// WithAttrs 在派生 logger 中保留额外属性。
func (h *contextHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &contextHandler{fallback: h.fallback.WithAttrs(attrs), bindings: append(slices.Clone(h.bindings), func(target slog.Handler) slog.Handler { return target.WithAttrs(attrs) })}
}

// WithGroup 在派生 logger 中保留分组。
func (h *contextHandler) WithGroup(name string) slog.Handler {
	return &contextHandler{fallback: h.fallback.WithGroup(name), bindings: append(slices.Clone(h.bindings), func(target slog.Handler) slog.Handler { return target.WithGroup(name) })}
}
