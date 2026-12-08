package sdk

import (
	"context"
	"encoding/hex"
	"fmt"
	"log/slog"
	"math"
	"os"
	"os/signal"
	"runtime/debug"
	"slices"
	"syscall"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/logscope"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
)

// LevelCritical marks failures that require immediate attention, such as data corruption.
const LevelCritical = slog.Level(12)

// levelOff suppresses logging when Core selects OFF.
const levelOff = slog.Level(math.MaxInt)

// logLevel stores the standalone process's effective level, initially INFO.
var logLevel slog.LevelVar

// setupLogging sends structured callback records to stderr with the component's dynamic level.
// Ignore pipe termination by subscribing to SIGPIPE without changing child-process behavior.
func setupLogging() {
	signal.Notify(make(chan os.Signal, 1), syscall.SIGPIPE)
	slog.SetDefault(slog.New(&callLogHandler{ambient: true, Handler: slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{AddSource: true, Level: &logLevel, ReplaceAttr: logLevelAttr})}))
}

// logLevelAttr renders custom levels while preserving the standard slog field format.
func logLevelAttr(groups []string, a slog.Attr) slog.Attr {
	if len(groups) == 0 && a.Key == slog.LevelKey && a.Value.Any() == LevelCritical {
		return slog.String(slog.LevelKey, "CRITICAL")
	}
	return a
}

// setLogLevel updates the supplied filter. UNSPECIFIED selects INFO.
func setLogLevel(level *slog.LevelVar, lv pb.LogLevel) {
	switch lv {
	case pb.LogLevel_LOG_LEVEL_DEBUG:
		level.Set(slog.LevelDebug)
	case pb.LogLevel_LOG_LEVEL_WARN:
		level.Set(slog.LevelWarn)
	case pb.LogLevel_LOG_LEVEL_ERROR:
		level.Set(slog.LevelError)
	case pb.LogLevel_LOG_LEVEL_CRITICAL:
		level.Set(LevelCritical)
	case pb.LogLevel_LOG_LEVEL_OFF:
		level.Set(levelOff)
	default:
		level.Set(slog.LevelInfo)
	}
}

// changeLogLevel validates and updates the Session filter and, for a standalone process, its default logger.
func (s *componentSession) changeLogLevel(in *wire.Inbound) wire.Response {
	request := &pb.LogSetLevelRequest{}
	if err := decodeInvocation(in.Payload, request); err != nil {
		return dispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, err.Error())
	}
	if _, ok := pb.LogLevel_name[int32(request.Level)]; !ok {
		return dispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "unknown log level")
	}
	setLogLevel(&s.level, request.Level)
	if !s.inProcess {
		setLogLevel(&logLevel, request.Level)
	}
	return adapterResponse(&pb.LogSetLevelResponse{}, nil)
}

// logPanic records a recovered panic at ERROR with a stack trace.
// Call it from the defer that recovers the panic to capture the panic site.
func logPanic(ctx context.Context, boundary string, p any) {
	contextLogger(ctx).Error(fmt.Sprintf("Recovered a panic in %s: %v", boundary, p), "panic", fmt.Sprint(p), "stack", string(debug.Stack()))
}

// contextLogger binds the supplied context for SDK diagnostics that may run outside the callback goroutine.
func contextLogger(ctx context.Context) *slog.Logger {
	return registry.BindLogger(ctx, componentLogger(ctx))
}

// configure uses Bootstrap to set Session identity and logging, including the standalone process's log level.
func (s *componentSession) configure(l launch, ack *pb.HelloAck, component string) {
	setLogLevel(&s.level, ack.GetBootstrap().GetLogLevel())
	if !s.inProcess {
		setLogLevel(&logLevel, ack.GetBootstrap().GetLogLevel())
	}
	s.source = []slog.Attr{
		slog.String("component", component), slog.String("plugin_id", l.pluginID),
		slog.String("session_id", hex.EncodeToString(ack.GetSessionId())),
		slog.String("generation_id", ack.GetBootstrap().GetGenerationId()),
	}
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
	var trace string
	var call uint64
	if !logscope.HasBoundCall(ctx) {
		trace, call = wire.CallLog(ctx)
	}
	if call != 0 && len(h.bindings) != 0 {
		target = target.WithAttrs([]slog.Attr{slog.Uint64(wire.LogCallIDKey, call)})
	}
	for _, bind := range h.bindings {
		target = bind(target)
	}
	if call != 0 {
		record.AddAttrs(slog.String("trace_id", trace), slog.Uint64("call_id", call))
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
