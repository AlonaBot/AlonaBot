package registry

import (
	"context"
	"log/slog"
	"slices"

	"github.com/AlonaBot/AlonaBot/internal/shared/logscope"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
)

// BindLogger retains a diagnostic's explicit context across goroutines and host logging handlers.
func BindLogger(ctx context.Context, logger *slog.Logger) *slog.Logger {
	return slog.New(&boundLogHandler{Handler: logger.Handler(), bind: func(context.Context) context.Context { return ctx }})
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

// ComponentLogger selects the component log destination and binds its Session identity in-process.
func ComponentLogger(ctx context.Context) *slog.Logger {
	s := componentFor(ctx)
	if s == nil || !s.InProcess {
		logger := slog.Default()
		if handler, ok := logger.Handler().(*callLogHandler); ok && handler.ambient {
			explicit := *handler
			explicit.ambient = false
			return slog.New(&explicit)
		}
		return logger
	}
	handler := s.Log
	if handler == nil {
		handler = slog.Default().Handler()
	}
	return slog.New(&componentLogHandler{Handler: &callLogHandler{Handler: handler.WithAttrs(s.Source)}, session: s})
}

type componentLogHandler struct {
	slog.Handler
	session *Component
}

// Enabled checks the Session's current log level.
func (h *componentLogHandler) Enabled(_ context.Context, level slog.Level) bool {
	return level >= h.session.Level.Level()
}

// WithAttrs adds attributes while retaining the Session's dynamic level.
func (h *componentLogHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &componentLogHandler{Handler: h.Handler.WithAttrs(attrs), session: h.session}
}

// WithGroup scopes attributes to a group while retaining the Session's dynamic level.
func (h *componentLogHandler) WithGroup(name string) slog.Handler {
	return &componentLogHandler{Handler: h.Handler.WithGroup(name), session: h.session}
}

// Logger binds the supplied context for SDK diagnostics that may run outside the callback goroutine.
func Logger(ctx context.Context) *slog.Logger {
	return BindLogger(ctx, ComponentLogger(ctx))
}

// callLogHandler attaches inbound call identity to contextual slog records.
type callLogHandler struct {
	slog.Handler
	bindings []func(slog.Handler) slog.Handler
	ambient  bool
}

// Handle adds call identity from an explicit context or the active callback on the default logger.
func (h *callLogHandler) Handle(ctx context.Context, record slog.Record) error {
	target := h.Handler
	if h.ambient && ctx == context.Background() {
		if active := logscope.Current(); active != nil && active.Err() == nil {
			ctx = active
		}
	}
	trace, call := wire.CallLog(ctx)
	if call != 0 && len(h.bindings) != 0 {
		target = target.WithAttrs([]slog.Attr{slog.Uint64(wire.LogCallIDKey, call)})
	}
	for _, bind := range h.bindings {
		target = bind(target)
	}
	if call != 0 {
		record.AddAttrs(slog.String("trace_id", trace), slog.Uint64("call_id", call))
		if route, ok := ctx.Value(LogRoute{}).(LogRoute); ok {
			record.AddAttrs(slog.String("route_id", route.ID))
			if route.SubPlugin != "" {
				record.AddAttrs(slog.String("sub_plugin", route.SubPlugin))
			}
		}
	}
	return target.Handle(ctx, record)
}

// WithAttrs retains callback identity when the caller binds additional attributes.
func (h *callLogHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	bound := *h
	if len(h.bindings) == 0 {
		bound.Handler = h.Handler.WithAttrs(attrs)
	} else {
		bound.bindings = append(slices.Clone(h.bindings), func(handler slog.Handler) slog.Handler { return handler.WithAttrs(attrs) })
	}
	return &bound
}

// WithGroup retains callback identity within a grouped logger.
func (h *callLogHandler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	bound := *h
	bound.bindings = append(slices.Clone(h.bindings), func(handler slog.Handler) slog.Handler { return handler.WithGroup(name) })
	return &bound
}

// AmbientHandler attaches the current callback identity to standalone logs.
func AmbientHandler(handler slog.Handler) slog.Handler {
	return &callLogHandler{ambient: true, Handler: handler}
}

// InProcessHandler returns the host log destination for an in-process callback.
func InProcessHandler(ctx context.Context) slog.Handler {
	s := componentFor(ctx)
	if s == nil || !s.InProcess {
		return nil
	}
	return s.Log
}

// LogRoute identifies the registered callback and its owning subplugin.
type LogRoute struct{ ID, SubPlugin string }
