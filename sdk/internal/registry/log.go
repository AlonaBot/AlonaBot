package registry

import (
	"context"
	"log/slog"

	"github.com/AlonaBot/AlonaBot/internal/logscope"
)

// BindLogger retains a diagnostic's explicit context across goroutines and host logging handlers.
func BindLogger(ctx context.Context, logger *slog.Logger) *slog.Logger {
	return slog.New(&boundLogHandler{Handler: logger.Handler(), bind: func(context.Context) context.Context { return ctx }})
}

// BindCallLogger keeps the call encoded in the logger's attributes and preserves the supplied context for the host.
func BindCallLogger(logger *slog.Logger) *slog.Logger {
	return slog.New(&boundLogHandler{Handler: logger.Handler(), bind: logscope.WithBoundCall})
}

// boundLogHandler applies the same context binding to filtering and delivery.
type boundLogHandler struct {
	slog.Handler
	bind func(context.Context) context.Context
}

// Enabled checks the destination using the bound context.
func (h *boundLogHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.Handler.Enabled(h.bind(ctx), level)
}

// Handle writes the record with the bound context.
func (h *boundLogHandler) Handle(ctx context.Context, record slog.Record) error {
	return h.Handler.Handle(h.bind(ctx), record)
}

// WithAttrs keeps the context when the destination gains attributes.
func (h *boundLogHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &boundLogHandler{Handler: h.Handler.WithAttrs(attrs), bind: h.bind}
}

// WithGroup keeps the context when the destination opens a group.
func (h *boundLogHandler) WithGroup(name string) slog.Handler {
	return &boundLogHandler{Handler: h.Handler.WithGroup(name), bind: h.bind}
}
