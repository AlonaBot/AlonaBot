// Package session manages Core connections, handshakes, activation, HTTP
// listeners, logging and runtime locks shared by native plugins and adapters.
package session

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/shared/inproc"
	"github.com/AlonaBot/AlonaBot/internal/shared/logscope"
	"github.com/AlonaBot/AlonaBot/internal/shared/oslock"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
	"github.com/AlonaBot/AlonaBot/sdk/internal/dbhook"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
	"google.golang.org/protobuf/proto"
)

// LevelCritical marks failures that require immediate attention, such as data corruption.
const LevelCritical = slog.Level(12)

// levelOff suppresses logging when Core selects OFF.
const levelOff = slog.Level(math.MaxInt)

// OnStopBudget bounds shutdown when the connection closes without STOPPING.
var OnStopBudget = 4 * time.Second

// HandshakeTimeout bounds the HELLO and HELLO_ACK exchange.
var HandshakeTimeout = 10 * time.Second

// logLevel stores the standalone process's effective level, initially INFO.
var logLevel slog.LevelVar

// AcquireRuntimeLock locks the component's runtime before opening its database or invoking user code.
// A lock held by a previous runtime or Core's shutdown copy makes startup fail immediately.
// Keep the lock file in place so every caller uses the same file for exclusion.
func AcquireRuntimeLock(path string) (*oslock.Lock, error) {
	switch {
	case path == "":
		return nil, errors.New("missing runtime lock path (the plugin must be started by Core)")
	case !filepath.IsAbs(path):
		return nil, fmt.Errorf("runtime lock path must be absolute, got %q", path)
	}
	l, err := oslock.TryLock(path)
	if errors.Is(err, oslock.ErrLocked) {
		return nil, fmt.Errorf("another instance or Core still holds runtime.lock, refusing to start: %w", err)
	}
	return l, err
}

// SetupLogging sends structured callback records to stderr with the component's dynamic level.
// Ignore pipe termination by subscribing to SIGPIPE without changing child-process behavior.
func SetupLogging() {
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

// LogPanic records a recovered panic at ERROR with a stack trace.
// Call it from the defer that recovers the panic to capture the panic site.
func LogPanic(ctx context.Context, boundary string, p any) {
	registry.Logger(ctx).Error(fmt.Sprintf("Recovered a panic in %s: %v", boundary, p), "panic", fmt.Sprint(p), "stack", string(debug.Stack()))
}

// DispatchError returns a payload-free response with the given code and safe message.
func DispatchError(code pb.ErrorCode, message string) wire.Response {
	return wire.Response{Err: &pb.ErrorInfo{Code: code, SafeMessage: message}}
}

// ProtoResponse encodes message and includes safe when encoding succeeds.
func ProtoResponse(message proto.Message, safe *pb.ErrorInfo) wire.Response {
	payload, err := registry.EncodeProtoPayload(message)
	if err != nil {
		return DispatchError(pb.ErrorCode_ERROR_CODE_INTERNAL, err.Error())
	}
	return wire.Response{Payload: payload, Err: safe}
}

// ConfigSafeError removes raw documents and their string values, longest first
// so a shorter value cannot expose a suffix of a longer secret.
func ConfigSafeError(err error, configs ...[]byte) string {
	var values []string
	var collect func(any)
	collect = func(value any) {
		switch v := value.(type) {
		case string:
			if v != "" {
				values = append(values, v)
			}
		case map[string]any:
			for _, item := range v {
				collect(item)
			}
		case []any:
			for _, item := range v {
				collect(item)
			}
		}
	}
	for _, cfg := range configs {
		collect(string(cfg))
		var value any
		if json.Unmarshal(cfg, &value) == nil {
			collect(value)
		}
	}
	slices.SortFunc(values, func(a, b string) int { return len(b) - len(a) })
	safe := err.Error()
	for _, value := range values {
		safe = strings.ReplaceAll(safe, value, "[redacted]")
	}
	return safe
}

// Runtime owns SDK runtime state for one launch. Standalone processes also publish it as their default Session.
// For in-process launches the runtime lock stays held until registered callbacks return.
type Runtime struct {
	registry.Component
	ctx        context.Context
	cancel     context.CancelFunc // cancels phase callbacks when preparation loses its connection or the Session closes
	database   *dbhook.Session
	callbacks  sync.WaitGroup
	callbackMu sync.Mutex // serializes callback admission with shutdown
	closing    bool
}

// NewRuntime creates the component lifetime and database scope, and publishes standalone launches.
func NewRuntime(inProcess bool) *Runtime {
	r := &Runtime{Component: registry.Component{InProcess: inProcess}, database: dbhook.New(!inProcess)}
	r.ctx, r.cancel = context.WithCancel(r.Context(context.Background()))
	if !inProcess {
		r.Publish()
	}
	return r
}

// Ctx returns the component lifetime context.
func (r *Runtime) Ctx() context.Context { return r.ctx }

// Cancel cancels the component lifetime context.
func (r *Runtime) Cancel() { r.cancel() }

// Database returns the component's database session scope.
func (r *Runtime) Database() *dbhook.Session { return r.database }

// Context associates ctx with this component and its database scope.
func (r *Runtime) Context(ctx context.Context) context.Context {
	return r.database.Context(r.Component.Context(ctx))
}

// Close cancels the Session and ends callback admission. In-process launches wait for callbacks before releasing the database.
func (r *Runtime) Close() error {
	r.cancel()
	r.callbackMu.Lock()
	r.closing = true
	r.callbackMu.Unlock()
	if r.InProcess {
		// Keep the runtime lock while user callbacks may still hold resources after a protocol timeout.
		r.callbacks.Wait()
	}
	r.Withdraw()
	return r.database.Close()
}

// BeginCallback records a callback unless shutdown has closed admission. Call EndCallback on success.
func (r *Runtime) BeginCallback() bool {
	r.callbackMu.Lock()
	defer r.callbackMu.Unlock()
	if r.closing {
		return false
	}
	r.callbacks.Add(1)
	return true
}

// AddCallback tracks an in-flight preparation callback unconditionally before admission closes.
func (r *Runtime) AddCallback() { r.callbacks.Add(1) }

// EndCallback marks one tracked callback complete.
func (r *Runtime) EndCallback() { r.callbacks.Done() }

// Configure uses Bootstrap to set Session identity and logging, including the standalone process's log level.
func (r *Runtime) Configure(l Launch, ack *pb.HelloAck, component string) {
	setLogLevel(&r.Level, ack.GetBootstrap().GetLogLevel())
	if !r.InProcess {
		setLogLevel(&logLevel, ack.GetBootstrap().GetLogLevel())
	}
	r.Source = []slog.Attr{
		slog.String("component", component), slog.String("plugin_id", l.PluginID),
		slog.String("session_id", hex.EncodeToString(ack.GetSessionId())),
		slog.String("generation_id", ack.GetBootstrap().GetGenerationId()),
	}
}

// changeLogLevel validates and updates the Session filter and, for a standalone process, its default logger.
func (r *Runtime) changeLogLevel(in *wire.Inbound) wire.Response {
	request := &pb.LogSetLevelRequest{}
	if err := registry.Decode(in.Payload, request); err != nil {
		return DispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, err.Error())
	}
	if _, ok := pb.LogLevel_name[int32(request.Level)]; !ok {
		return DispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "unknown log level")
	}
	setLogLevel(&r.Level, request.Level)
	if !r.InProcess {
		setLogLevel(&logLevel, request.Level)
	}
	return ProtoResponse(&pb.LogSetLevelResponse{}, nil)
}

// Handler binds each incoming callback to this component and its log destination.
func (r *Runtime) Handler(next wire.Handler, subPlugins map[string]string) wire.Handler {
	return func(ctx context.Context, in *wire.Inbound) wire.Response {
		if !r.BeginCallback() {
			return DispatchError(pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, "plugin session has stopped")
		}
		defer r.EndCallback()
		if in.Target == wire.ServiceLogSetLevel {
			return r.changeLogLevel(in)
		}
		ctx = r.Context(ctx)
		ctx = context.WithValue(ctx, registry.LogRoute{}, registry.LogRoute{ID: in.Target, SubPlugin: subPlugins[in.Target]})
		if r.InProcess && r.Log != nil {
			ctx = inproc.WithLogHandler(ctx, registry.ComponentLogger(ctx).Handler(), r.Log)
		}
		ctx, leave := EnterComponentLog(ctx)
		defer leave()
		return next(ctx, in)
	}
}

// EnterComponentLog registers the component on the goroutine that executes the callback.
func EnterComponentLog(ctx context.Context) (context.Context, func()) {
	if handler := registry.InProcessHandler(ctx); handler != nil {
		if current, _ := inproc.LogHandler(ctx); current == nil {
			ctx = inproc.WithLogHandler(ctx, registry.ComponentLogger(ctx).Handler(), handler)
		}
	}
	var component context.Context
	if handler, source := inproc.LogHandler(ctx); handler != nil {
		component = inproc.WithLogHandler(context.Background(), handler, source)
	}
	owner := ctx
	route, _ := ctx.Value(registry.LogRoute{}).(registry.LogRoute)
	if route.ID == wire.ServiceAdapterInstanceStart || route.ID == wire.ServiceAdapterInstanceStop {
		// Account lifecycle logs use only the component identity; callbacks still need the wire deadline.
		owner = component
		if owner == nil {
			owner = context.Background()
		}
	}
	return logscope.EnterComponent(ctx, owner, component)
}
