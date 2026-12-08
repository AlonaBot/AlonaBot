package logging

import (
	"context"
	"log/slog"
	"slices"

	"github.com/AlonaBot/AlonaBot/internal/inproc"
	"github.com/AlonaBot/AlonaBot/internal/logscope"
)

// contextHandler 将同进程组件的默认 slog 调用送到已绑定的组件出口。
type contextHandler struct {
	output   *Output
	fallback slog.Handler
	bindings []func(slog.Handler) slog.Handler
}

// componentTarget 只接管自己的组件出口，避免宿主重新接管嵌入 Core 转发的记录。
func (h *contextHandler) componentTarget(ctx context.Context) slog.Handler {
	target, source := inproc.LogHandler(ctx)
	buffered, _ := source.(*bufferedHandler)
	if buffered != nil && buffered.output == h.output {
		return target
	}
	return nil
}

// target 优先沿用显式上下文；默认日志可从当前登记恢复组件和调用。
func (h *contextHandler) target(ctx context.Context) (slog.Handler, context.Context) {
	if logscope.HasBoundCall(ctx) {
		return h.fallback, ctx
	}
	target := h.componentTarget(ctx)
	if target == nil && ctx == context.Background() {
		if active := logscope.Current(); active != nil {
			target = h.componentTarget(active)
			if target != nil && active.Err() == nil {
				ctx = active
			}
		}
	}
	if target == nil {
		return h.fallback, ctx
	}
	for _, bind := range h.bindings {
		target = bind(target)
	}
	return target, ctx
}

// Enabled 按实际产生日志的来源判断阈值。
func (h *contextHandler) Enabled(ctx context.Context, level slog.Level) bool {
	target, ctx := h.target(ctx)
	return target.Enabled(ctx, level)
}

// Handle 保留上下文与已有属性并写入实际来源出口。
func (h *contextHandler) Handle(ctx context.Context, record slog.Record) error {
	target, ctx := h.target(ctx)
	return target.Handle(ctx, record)
}

// WithAttrs 在派生 logger 中保留额外属性。
func (h *contextHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &contextHandler{output: h.output, fallback: h.fallback.WithAttrs(attrs), bindings: append(slices.Clone(h.bindings), func(target slog.Handler) slog.Handler { return target.WithAttrs(attrs) })}
}

// WithGroup 在派生 logger 中保留分组。
func (h *contextHandler) WithGroup(name string) slog.Handler {
	return &contextHandler{output: h.output, fallback: h.fallback.WithGroup(name), bindings: append(slices.Clone(h.bindings), func(target slog.Handler) slog.Handler { return target.WithGroup(name) })}
}
