package sdk

import (
	"context"
	"errors"
	"sync"

	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/shared/componentresources"
	"github.com/AlonaBot/AlonaBot/internal/shared/inproc"
	"github.com/AlonaBot/AlonaBot/internal/shared/logscope"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
	"github.com/AlonaBot/AlonaBot/sdk/internal/dbhook"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
)

// inProcessLaunch builds TCP launch settings from Core's in-process parameters.
func inProcessLaunch(l *inproc.Launch) (launch, error) {
	if l == nil {
		return launch{}, errors.New("in-process launch is nil")
	}
	return launch{pluginID: l.PluginID, transport: wire.TransportTCP, addr: l.Addr, secret: l.Secret, digest: l.BuildDigest, runtimeLockPath: l.RuntimeLockPath, log: l.Log, inProcess: true}, nil
}

// componentSession owns SDK runtime state for one launch. Standalone processes also publish it as their default Session.
// For in-process launches the runtime lock stays held until registered callbacks return.
type componentSession struct {
	registry.Component
	ctx        context.Context
	cancel     context.CancelFunc // cancels phase callbacks when preparation loses its connection or the Session closes
	database   *dbhook.Session
	callbacks  sync.WaitGroup
	callbackMu sync.Mutex // serializes callback admission with shutdown
	closing    bool
}

// launchAccess keeps the SDK entry points private to internal launchers.
type launchAccess = inproc.Access[componentRunner]

type componentRunner struct{}

var _ inproc.Source[componentRunner] = (*Plugin)(nil)
var _ inproc.Runner[*Plugin, adapterBinding] = componentRunner{}

// PluginResources selects the plugin resources for this entry.
func (componentRunner) PluginResources(p *Plugin, entry string) (componentresources.Binding, error) {
	return p.metadata.BindingFor(entry, manifest.RolePlugin, "")
}

// Plugin starts a plugin with the host's explicit parameters.
func (componentRunner) Plugin(p *Plugin, l *inproc.Launch) error {
	launch, err := inProcessLaunch(l)
	if err != nil {
		return err
	}
	return run(p, launch, l.Binding)
}

// PluginProcess starts a standalone plugin with explicitly bound resources.
func (componentRunner) PluginProcess(p *Plugin, binding componentresources.Binding) error {
	return runProcess(p, binding)
}

// Adapter starts a bound adapter inside the host process.
func (componentRunner) Adapter(a adapterBinding, l *inproc.Launch) error {
	launch, err := inProcessLaunch(l)
	if err != nil {
		return err
	}
	return runAdapterSession(a, launch, l.Binding, l.AdapterFixture)
}

// AdapterProcess starts a standalone adapter with explicitly bound resources.
func (componentRunner) AdapterProcess(a adapterBinding, binding componentresources.Binding) error {
	return runAdapterProcess(a, binding)
}

// newComponentSession creates the component lifetime and database scope, and publishes standalone launches.
func newComponentSession(inProcess bool) *componentSession {
	s := &componentSession{Component: registry.Component{InProcess: inProcess}, database: dbhook.New(!inProcess)}
	s.ctx, s.cancel = context.WithCancel(s.context(context.Background()))
	if !inProcess {
		s.Publish()
	}
	return s
}

// context associates ctx with this component and its database scope.
func (s *componentSession) context(ctx context.Context) context.Context {
	return s.database.Context(s.Context(ctx))
}

// close cancels the Session and ends callback admission. In-process launches wait for callbacks before releasing the database.
func (s *componentSession) close() error {
	s.cancel()
	s.callbackMu.Lock()
	s.closing = true
	s.callbackMu.Unlock()
	if s.InProcess {
		// Keep the runtime lock while user callbacks may still hold resources after a protocol timeout.
		s.callbacks.Wait()
	}
	s.Withdraw()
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
func (s *componentSession) handler(next wire.Handler, subPlugins map[string]string) wire.Handler {
	return func(ctx context.Context, in *wire.Inbound) wire.Response {
		if !s.beginCallback() {
			return dispatchError(pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, "plugin session has stopped")
		}
		defer s.callbacks.Done()
		if in.Target == wire.ServiceLogSetLevel {
			return s.changeLogLevel(in)
		}
		ctx = s.context(ctx)
		ctx = context.WithValue(ctx, registry.LogRoute{}, registry.LogRoute{ID: in.Target, SubPlugin: subPlugins[in.Target]})
		if s.InProcess && s.Log != nil {
			ctx = inproc.WithLogHandler(ctx, registry.ComponentLogger(ctx).Handler(), s.Log)
		}
		ctx, leave := enterComponentLog(ctx)
		defer leave()
		return next(ctx, in)
	}
}

// enterComponentLog registers the component on the goroutine that executes the callback.
func enterComponentLog(ctx context.Context) (context.Context, func()) {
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
