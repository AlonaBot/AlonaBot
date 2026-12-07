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
	"github.com/AlonaBot/AlonaBot/internal/wire"
)

// LevelCritical 标记数据损坏或组件无法继续运行、需要立即处理的严重故障。
const LevelCritical = slog.Level(12)

// levelOff 高于任何记录的级别：Core 下发 OFF 时本进程不输出任何记录。
const levelOff = slog.Level(math.MaxInt)

// logLevel 是本进程的生效日志级别；收到 Bootstrap 之前为 INFO。
var logLevel slog.LevelVar

// setupLogging sends structured callback records to stderr with the component's dynamic level.
// Ignore pipe termination by subscribing to SIGPIPE without changing child-process behavior.
func setupLogging() {
	signal.Notify(make(chan os.Signal, 1), syscall.SIGPIPE)
	slog.SetDefault(slog.New(&callLogHandler{Handler: slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{AddSource: true, Level: &logLevel, ReplaceAttr: logLevelAttr})}))
}

// logLevelAttr 保留 slog 的标准字段格式，仅替换自定义级别的文本。
func logLevelAttr(groups []string, a slog.Attr) slog.Attr {
	if len(groups) == 0 && a.Key == slog.LevelKey && a.Value.Any() == LevelCritical {
		return slog.String(slog.LevelKey, "CRITICAL")
	}
	return a
}

// setLogLevel 按 Core 下发的级别在进程内过滤；UNSPECIFIED 按 INFO 处理。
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

// changeLogLevel 校验并更新本 Session 的日志级别，独立进程同时更新全局默认日志级别。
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

// logPanic 把调用边界捕获的 panic 记为一条 ERROR，堆栈放在 stack 字段；
// 只能在 recover 所在的 defer 中调用，堆栈才包含 panic 的位置。
func logPanic(ctx context.Context, boundary string, p any) {
	componentLogger(ctx).ErrorContext(ctx, fmt.Sprintf("Recovered a panic in %s: %v", boundary, p), "panic", fmt.Sprint(p), "stack", string(debug.Stack()))
}

// configure 从 Bootstrap 初始化 Session 的日志级别和来源属性，独立进程同时初始化全局日志级别。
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
}

// Handle adds the wire trace and call identifier when the context owns a callback.
func (h *callLogHandler) Handle(ctx context.Context, record slog.Record) error {
	target := h.Handler
	trace, call := wire.CallLog(ctx)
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
	if len(h.bindings) == 0 {
		return &callLogHandler{Handler: h.Handler.WithAttrs(attrs)}
	}
	return &callLogHandler{Handler: h.Handler, bindings: append(slices.Clone(h.bindings), func(handler slog.Handler) slog.Handler { return handler.WithAttrs(attrs) })}
}

// WithGroup retains callback identity within a grouped logger.
func (h *callLogHandler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	return &callLogHandler{Handler: h.Handler, bindings: append(slices.Clone(h.bindings), func(handler slog.Handler) slog.Handler { return handler.WithGroup(name) })}
}
