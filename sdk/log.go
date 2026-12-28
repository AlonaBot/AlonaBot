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
	"syscall"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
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
	slog.SetDefault(slog.New(registry.AmbientHandler(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{AddSource: true, Level: &logLevel, ReplaceAttr: logLevelAttr}))))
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
	if err := registry.Decode(in.Payload, request); err != nil {
		return dispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, err.Error())
	}
	if _, ok := pb.LogLevel_name[int32(request.Level)]; !ok {
		return dispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "unknown log level")
	}
	setLogLevel(&s.Level, request.Level)
	if !s.InProcess {
		setLogLevel(&logLevel, request.Level)
	}
	return adapterResponse(&pb.LogSetLevelResponse{}, nil)
}

// logPanic records a recovered panic at ERROR with a stack trace.
// Call it from the defer that recovers the panic to capture the panic site.
func logPanic(ctx context.Context, boundary string, p any) {
	registry.Logger(ctx).Error(fmt.Sprintf("Recovered a panic in %s: %v", boundary, p), "panic", fmt.Sprint(p), "stack", string(debug.Stack()))
}

// configure uses Bootstrap to set Session identity and logging, including the standalone process's log level.
func (s *componentSession) configure(l launch, ack *pb.HelloAck, component string) {
	setLogLevel(&s.Level, ack.GetBootstrap().GetLogLevel())
	if !s.InProcess {
		setLogLevel(&logLevel, ack.GetBootstrap().GetLogLevel())
	}
	s.Source = []slog.Attr{
		slog.String("component", component), slog.String("plugin_id", l.pluginID),
		slog.String("session_id", hex.EncodeToString(ack.GetSessionId())),
		slog.String("generation_id", ack.GetBootstrap().GetGenerationId()),
	}
}
