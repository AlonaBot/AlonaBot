package sdk

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"

	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/componentresources"
	"github.com/AlonaBot/AlonaBot/internal/inproc"
	"github.com/AlonaBot/AlonaBot/internal/logscope"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"github.com/AlonaBot/AlonaBot/sdk/internal/dbhook"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
)

// runInProcess runs a plugin with explicit Core parameters and shares the host process environment.
func runInProcess(root *Plugin, l *inproc.Launch) error {
	launch, err := inProcessLaunch(l)
	if err != nil {
		return err
	}
	return run(root, launch, l.Binding)
}

// runAdapterInProcess runs an adapter with explicit Core parameters and the normal Session lifecycle.
func runAdapterInProcess(a adapterBinding, l *inproc.Launch) error {
	launch, err := inProcessLaunch(l)
	if err != nil {
		return err
	}
	return runAdapterSession(a, launch, l.Binding, l.AdapterFixture)
}

// inProcessLaunch builds TCP launch settings from Core's in-process parameters.
func inProcessLaunch(l *inproc.Launch) (launch, error) {
	if l == nil {
		return launch{}, errors.New("in-process launch is nil")
	}
	return launch{pluginID: l.PluginID, transport: wire.TransportTCP, addr: l.Addr, secret: l.Secret, digest: l.BuildDigest, runtimeLockPath: l.RuntimeLockPath, log: l.Log, inProcess: true}, nil
}

type componentContextKey struct{}

// componentSession owns SDK runtime state for one launch. Standalone processes also publish it as their default Session.
// For in-process launches the runtime lock stays held until registered callbacks return.
type componentSession struct {
	plugin       *Plugin // bound during preparation; HTTP and lifecycle callbacks share this configuration owner
	ctx          context.Context
	cancel       context.CancelFunc // cancels phase callbacks when preparation loses its connection or the Session closes
	database     *dbhook.Session
	active       atomic.Pointer[activation]
	translations atomic.Pointer[translationSession]
	level        slog.LevelVar
	log          slog.Handler // Core's log handler, or nil to use the default
	source       []slog.Attr
	inProcess    bool
	callbacks    sync.WaitGroup
	callbackMu   sync.Mutex // serializes callback admission with shutdown
	closing      bool
}

var defaultSession atomic.Pointer[componentSession]

// init connects the in-process launch and component lookup hooks to the SDK registries.
func init() {
	inproc.Plugin = func(plugin any, l *inproc.Launch) error { return runInProcess(plugin.(*Plugin), l) }
	inproc.PluginEntry = func(plugin any) string { return plugin.(*Plugin).entry }
	inproc.PluginResources = func(plugin any, entry string) (componentresources.Binding, error) {
		return plugin.(*Plugin).metadata.BindingFor(entry, manifest.RolePlugin, "")
	}
	inproc.PluginProcess = func(plugin any, binding componentresources.Binding) error {
		return runProcess(plugin.(*Plugin), binding)
	}
	inproc.Adapter = adapterRunner{}
	dbhook.Logger = componentLogger

	registry.Parent = func(ctx context.Context) (*wire.Inbound, bool) {
		c, ok := ctx.Value(rpcContextKey{}).(*invocation)
		if !ok {
			return nil, false
		}
		return c.inbound, c.active.Load()
	}
	registry.Action = func(ctx context.Context, to, name string, version uint32, params any) (json.RawMessage, error) {
		return callAction(ctx, nil, to, name, version, params, "")
	}

	registry.Translate = translateDefault
	registry.SessionDataDir = dataDir
	registry.SessionPackageDir = packageDir
	registry.ProfileOverrides = profileOverrides
	registry.Session = currentSession
	registry.Call = callService
	registry.Decode = decodeInvocation
	registry.Logger = contextLogger
	registry.Runtime = func(ctx context.Context) (string, string, map[string][]byte, bool) {
		l := componentFor(ctx).active.Load().l
		return l.pluginID, l.entryPackage, l.serviceSchemas, l.inferSchemas
	}
}

type adapterRunner struct{}

// Run starts the bridged adapter inside the host process.
func (adapterRunner) Run(a any, l *inproc.Launch) error {
	return runAdapterInProcess(a.(adapterBinding), l)
}

// RunProcess starts the bridged adapter as a standalone test process with explicit resources.
func (adapterRunner) RunProcess(a any, binding componentresources.Binding) error {
	return runAdapterProcess(a.(adapterBinding), binding)
}

// newComponentSession creates the component lifetime and database scope, and publishes standalone launches.
func newComponentSession(inProcess bool) *componentSession {
	s := &componentSession{inProcess: inProcess, database: dbhook.New(!inProcess)}
	s.ctx, s.cancel = context.WithCancel(s.context(context.Background()))
	if !inProcess {
		defaultSession.Store(s)
	}
	return s
}

// context associates ctx with this component and its database scope.
func (s *componentSession) context(ctx context.Context) context.Context {
	return s.database.Context(context.WithValue(ctx, componentContextKey{}, s))
}

// componentFor uses the component attached to ctx or the standalone process default.
func componentFor(ctx context.Context) *componentSession {
	if s, ok := ctx.Value(componentContextKey{}).(*componentSession); ok {
		return s
	}
	return defaultSession.Load()
}

// close cancels the Session and ends callback admission. In-process launches wait for callbacks before releasing the database.
func (s *componentSession) close() error {
	s.cancel()
	s.callbackMu.Lock()
	s.closing = true
	s.callbackMu.Unlock()
	if s.inProcess {
		// Keep the runtime lock while user callbacks may still hold resources after a protocol timeout.
		s.callbacks.Wait()
	}
	defaultSession.CompareAndSwap(s, nil)
	return s.database.Close()
}

// beginCallback records a callback unless shutdown has closed admission. The caller must call callbacks.Done on success.
func (s *componentSession) beginCallback() bool {
	s.callbackMu.Lock()
	defer s.callbackMu.Unlock()
	if s.closing {
		return false
	}
	s.callbacks.Add(1)
	return true
}

// handler binds each incoming callback to this component and its log destination.
func (s *componentSession) handler(next wire.Handler) wire.Handler {
	return func(ctx context.Context, in *wire.Inbound) wire.Response {
		if !s.beginCallback() {
			return dispatchError(pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, "plugin session has stopped")
		}
		defer s.callbacks.Done()
		if in.Target == wire.ServiceLogSetLevel {
			return s.changeLogLevel(in)
		}
		ctx = s.context(ctx)
		if s.inProcess && s.log != nil {
			ctx = inproc.WithLogHandler(ctx, componentLogger(ctx).Handler(), s.log)
		}
		scope := ctx
		if in.Target == wire.ServiceAdapterInstanceStart || in.Target == wire.ServiceAdapterInstanceStop {
			// Account lifecycle callbacks use the component identity even when Core invokes them over Wire.
			scope = s.ctx
		}
		defer enterComponentLog(scope)()
		return next(ctx, in)
	}
}

// enterComponentLog registers the component on the goroutine that executes the callback.
func enterComponentLog(ctx context.Context) func() {
	s := componentFor(ctx)
	if s.inProcess && s.log != nil {
		if handler, _ := inproc.LogHandler(ctx); handler == nil {
			ctx = inproc.WithLogHandler(ctx, componentLogger(ctx).Handler(), s.log)
		}
	}
	return logscope.Enter(ctx)
}

// componentLogger selects the component log destination and binds its Session identity in-process.
func componentLogger(ctx context.Context) *slog.Logger {
	s := componentFor(ctx)
	if s == nil || !s.inProcess {
		logger := slog.Default()
		if handler, ok := logger.Handler().(*callLogHandler); ok && handler.ambient {
			explicit := *handler
			explicit.ambient = false
			return slog.New(&explicit)
		}
		return logger
	}
	handler := s.log
	if handler == nil {
		handler = slog.Default().Handler()
	}
	return slog.New(&componentLogHandler{Handler: &callLogHandler{Handler: handler.WithAttrs(s.source)}, session: s})
}

type componentLogHandler struct {
	slog.Handler
	session *componentSession
}

// Enabled checks the Session's current log level.
func (h *componentLogHandler) Enabled(_ context.Context, level slog.Level) bool {
	return level >= h.session.level.Level()
}

// WithAttrs adds attributes while retaining the Session's dynamic level.
func (h *componentLogHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &componentLogHandler{Handler: h.Handler.WithAttrs(attrs), session: h.session}
}

// WithGroup scopes attributes to a group while retaining the Session's dynamic level.
func (h *componentLogHandler) WithGroup(name string) slog.Handler {
	return &componentLogHandler{Handler: h.Handler.WithGroup(name), session: h.session}
}
