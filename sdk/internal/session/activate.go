package session

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
)

// Activation coordinates the Session's transition from prepared to ready and through shutdown.
type Activation struct {
	l             Launch
	ack           *pb.HelloAck // supplies the Session ID, negotiated protocol and Bootstrap
	onReady       func(context.Context) error
	readyConfig   []byte // effective configuration used to redact OnReady failures
	onActivated   func(context.Context)
	activatedDone chan struct{} // published under readyMu and closed when OnActivated returns
	onSleep       func(context.Context) error
	onStop        func(context.Context) error
	sess          *wire.Session // owns the connection after preparation

	readyMu sync.Mutex    // serializes the ACTIVATED write and ready publication with request admission
	ready   atomic.Bool   // true only after ACTIVATED has been written and until stopping begins
	readyCh chan struct{} // closed once activation has succeeded
	started atomic.Bool   // latches the first ACTIVATE frame
	// failOnce publishes only the first activation failure.
	failOnce sync.Once
	// failErr holds one failure so the publisher can proceed before waitReady receives it.
	failErr chan error

	// lifetime is canceled when the Session stops. Background work should observe it.
	lifetime context.Context
	// stopLifetime cancels the background context.
	stopLifetime context.CancelFunc
	stopping     atomic.Bool // latches the first STOPPING frame
	// shutdownOnce runs the shutdown sequence at most once.
	shutdownOnce sync.Once
	finished     chan struct{} // closed after shutdown callbacks finish or time out and the Session closes
}

// StartOptions binds the component callbacks and handlers for one prepared Session.
type StartOptions struct {
	Launch      Launch
	Ack         *pb.HelloAck
	OnReady     func(context.Context) error
	ReadyConfig []byte
	OnActivated func(context.Context)
	OnSleep     func(context.Context) error
	OnStop      func(context.Context) error
	Handler     func(lifetime context.Context) wire.Handler
	SubPlugins  map[string]string
	Event       func(a *Activation) func(*pb.Envelope, func())
	BeforeStart func(a *Activation, sess *wire.Session)
}

// StartActivation starts a prepared Session and waits for Core activation to succeed.
// On success, Serve owns the stop path.
func StartActivation(conn *wire.Conn, opts StartOptions) (*wire.Session, *Activation, error) {
	l := opts.Launch
	a := &Activation{
		l: l, ack: opts.Ack, onReady: opts.OnReady, readyConfig: opts.ReadyConfig,
		onActivated: opts.OnActivated, onSleep: opts.OnSleep, onStop: opts.OnStop,
		readyCh: make(chan struct{}), failErr: make(chan error, 1), finished: make(chan struct{}),
	}
	a.lifetime, a.stopLifetime = context.WithCancel(l.Runtime.ctx)
	limits := opts.Ack.GetBootstrap().GetSessionLimits()
	var eventHandler func(*pb.Envelope, func())
	if opts.Event != nil {
		eventHandler = opts.Event(a)
	}
	a.sess = wire.New(conn, wire.Options{
		Local: pb.InitiatorSide_INITIATOR_SIDE_PLUGIN, SessionID: opts.Ack.GetSessionId(), ProtocolMinor: opts.Ack.GetChosenMinor(),
		SourcePluginID: l.PluginID, Handler: l.Runtime.Handler(opts.Handler(a.lifetime), opts.SubPlugins), Admit: a.admit, Control: a.control,
		Event:       eventHandler,
		MaxInflight: int(limits.GetMaxInflight()), MaxBytes: int64(limits.GetMaxPayloadBytes()), DefaultDeadline: time.Duration(limits.GetRequestTimeoutMs()) * time.Millisecond,
	})
	if opts.BeforeStart != nil {
		opts.BeforeStart(a, a.sess)
	}
	if l.HTTP != nil {
		l.HTTP.Activate(a)
	}
	a.publish()
	a.sess.Start() // publish the Session before the read loop can invoke callbacks
	if err := a.waitReady(); err != nil {
		return nil, nil, err
	}
	return a.sess, a, nil
}

// Ready reports whether activation has published readiness.
func (a *Activation) Ready() bool { return a.ready.Load() }

// Stopping reports whether shutdown has started.
func (a *Activation) Stopping() bool { return a.stopping.Load() }

// Admitting waits for any in-flight readiness publication and reports whether callbacks may start.
func (a *Activation) Admitting() bool {
	a.readyMu.Lock()
	ready := a.ready.Load() && !a.stopping.Load()
	a.readyMu.Unlock()
	return ready
}

// Lifetime returns the background context canceled when the Session stops.
func (a *Activation) Lifetime() context.Context { return a.lifetime }

// Runtime returns the owning component runtime.
func (a *Activation) Runtime() *Runtime { return a.l.Runtime }

// admit rejects inbound business requests until the Session is ready.
func (a *Activation) admit(*wire.Inbound) *pb.ErrorInfo {
	// Wait for publication if the peer can already see ACTIVATED.
	a.readyMu.Lock()
	defer a.readyMu.Unlock()
	if !a.ready.Load() {
		return &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, SafeMessage: "plugin is not ready yet"}
	}
	return nil
}

// fail publishes the first activation error to waitReady.
func (a *Activation) fail(err error) {
	a.failOnce.Do(func() { a.failErr <- err })
}

// control dispatches validated lifecycle frames on the read loop.
func (a *Activation) control(env *pb.Envelope) error {
	msg, err := validate.DecodeControl(env)
	if err != nil {
		return err
	}
	switch m := msg.(type) {
	case *pb.Activate:
		if a.started.Swap(true) {
			return errors.New("duplicate ACTIVATE")
		}
		if m.GetGenerationId() != a.ack.GetBootstrap().GetGenerationId() {
			return fmt.Errorf("ACTIVATE generation %q does not match Bootstrap", m.GetGenerationId())
		}
		go a.runOnReady(m)
		return nil
	case *pb.Stopping:
		if a.stopping.Swap(true) {
			return errors.New("duplicate STOPPING")
		}

		// Close admission on the read loop so later requests cannot start.
		// Take readyMu before closing the gate so an in-flight ACTIVATED write can
		// publish readiness and register its callback before shutdown proceeds.
		a.readyMu.Lock()
		a.ready.Store(false)
		a.readyMu.Unlock()
		go a.shutdown(time.UnixMilli(m.GetDeadlineUnixMs()), m.GetReason())
		return nil
	}
	return fmt.Errorf("unexpected %s during activation", env.GetKind())
}

// runOnReady reports an OnReady error or timeout, or opens admission after acknowledging activation.
func (a *Activation) runOnReady(m *pb.Activate) {
	// 1. Run OnReady within the ACTIVATE deadline. Bound the wait even if user code ignores cancellation.
	const phase = "OnReady"
	observedAt := time.Now()
	deadline := time.UnixMilli(m.GetOnReadyDeadlineUnixMs())
	ctx, cancel := context.WithDeadline(a.l.Runtime.ctx, deadline)
	defer cancel()
	errc := make(chan error, 1)
	if !a.l.Runtime.BeginCallback() {
		a.fail(errcode.FailedPrecondition.New("plugin session has stopped"))
		return
	}
	go func() {
		defer a.l.Runtime.EndCallback()
		errc <- RunLifecycleCallback(ctx, phase, a.ack.GetSessionId(), a.onReady)
	}()
	timer := time.NewTimer(time.Until(deadline))
	defer timer.Stop()
	select {
	case err := <-errc:
		if err != nil {
			registry.ComponentLogger(a.l.Runtime.ctx).Error(fmt.Sprintf("Lifecycle callback OnReady failed: %v", err), "err", err)
			a.reportFailure(pb.ErrorCode_ERROR_CODE_PLUGIN_NOT_READY, "OnReady returned an error", err)
			return
		}
	case <-timer.C:
		registry.Logger(ctx).Debug(fmt.Sprintf("Lifecycle callback %s exceeded its execution deadline", phase), "phase", phase, "outcome", "timeout",
			"observed_ns", time.Since(observedAt).Nanoseconds(), "lifecycle_session_id", hex.EncodeToString(a.ack.GetSessionId()))
		a.reportFailure(pb.ErrorCode_ERROR_CODE_DEADLINE_EXCEEDED, "OnReady exceeded its budget", nil)
		return
	}

	// 2. Hold readyMu across the ACTIVATED write and ready publication so the first request can enter.
	a.readyMu.Lock()
	defer a.readyMu.Unlock()
	if err := a.sess.SendControlSync(pb.FrameKind_FRAME_KIND_ACTIVATED, &pb.Activated{GenerationId: m.GetGenerationId(), Ready: true}); err != nil {
		a.fail(fmt.Errorf("write ACTIVATED: %w", err))
		return
	}
	a.ready.Store(true)

	// 3. Track OnActivated before releasing readyMu so an immediate STOPPING can wait for it.
	if a.onActivated != nil && a.l.Runtime.BeginCallback() {
		a.activatedDone = make(chan struct{})
		go func() {
			defer close(a.activatedDone)
			defer a.l.Runtime.EndCallback()
			_ = RunLifecycleCallback(a.lifetime, "OnActivated", a.ack.GetSessionId(), func(ctx context.Context) error {
				a.onActivated(ctx)
				return nil
			})
		}()
	}

	close(a.readyCh)
}

// reportFailure sends only the safe message to Core and returns the local cause to waitReady.
func (a *Activation) reportFailure(code pb.ErrorCode, safe string, cause error) {
	// Hold readyMu until the failure is published so waitReady cannot mistake the close for a lost connection.
	a.readyMu.Lock()
	defer a.readyMu.Unlock()
	env, err := wire.ControlEnvelope(a.ack.GetSessionId(), a.ack.GetChosenMinor(), a.l.PluginID, pb.FrameKind_FRAME_KIND_SESSION_ERROR,
		&pb.SessionError{FailedPhase: pb.SessionPhase_SESSION_PHASE_ON_READY})
	if err == nil {
		message := safe
		if cause != nil {
			message += ": " + ConfigSafeError(cause, a.readyConfig, []byte(a.ack.GetBootstrap().GetCandidateConfigJson()))
		}
		env.Error = &pb.ErrorInfo{Code: code, SafeMessage: message}
		_ = a.sess.SendEnvelopeSync(env)
	}
	_ = a.sess.Close()
	if cause != nil {
		a.fail(fmt.Errorf("%s: %w", safe, cause))
	} else {
		a.fail(errors.New(safe))
	}
}

// shutdown closes admission and runs shutdown once, using the given deadline for all waits.
// On idle shutdown it calls OnSleep before OnStop.
func (a *Activation) shutdown(deadline time.Time, reason pb.StopReason) {
	a.shutdownOnce.Do(func() {
		// 1. Stop accepting work and cancel the background context.
		a.ready.Store(false)
		a.stopLifetime()
		go a.l.CloseHTTP(deadline)

		// 2. Give OnActivated the remaining stop budget to exit before starting shutdown callbacks.
		a.readyMu.Lock()
		activatedDone := a.activatedDone
		a.readyMu.Unlock()
		if activatedDone != nil {
			timer := time.NewTimer(time.Until(deadline))
			select {
			case <-activatedDone:
			case <-timer.C:
				registry.ComponentLogger(a.l.Runtime.ctx).Warn("Stopped waiting for OnActivated because the stop deadline elapsed")
			}
			timer.Stop()
		}

		// 3. Run shutdown callbacks with a fresh deadline context, then close HTTP and database resources.
		ctx, cancel := context.WithDeadline(a.l.Runtime.ctx, deadline)
		done := make(chan struct{})
		if !a.l.Runtime.BeginCallback() {
			cancel()
			_ = a.sess.Close()
			close(a.finished)
			return
		}
		go func() {
			defer a.l.Runtime.EndCallback()
			defer close(done)
			if reason == pb.StopReason_STOP_REASON_IDLE {
				runStopCallback(ctx, "OnSleep", a.onSleep)
			}
			runStopCallback(ctx, "OnStop", a.onStop)
		}()
		timer := time.NewTimer(time.Until(deadline))
		select {
		case <-done:
		case <-timer.C:
			registry.ComponentLogger(a.l.Runtime.ctx).Warn("Stopped waiting for lifecycle callbacks because the stop deadline elapsed")
		}
		timer.Stop()
		cancel()
		a.l.CloseHTTP(deadline)
		if err := a.l.Runtime.database.Close(); err != nil {
			registry.ComponentLogger(a.l.Runtime.ctx).Error(fmt.Sprintf("Failed to close the plugin database: %v", err), "err", err)
		}

		// 4. Close the Session and release Serve.
		_ = a.sess.Close()
		close(a.finished)
	})
}

// Serve returns after a requested stop, or shuts down and returns the transport error if Core disconnects.
func Serve(sess *wire.Session, a *Activation) error {
	select {
	case <-a.finished:
		return nil
	case <-sess.Done():
	}
	if a.stopping.Load() {
		<-a.finished
		return nil
	}
	a.shutdown(time.Now().Add(OnStopBudget), pb.StopReason(0))
	return fmt.Errorf("connection to Core lost: %w", sess.Err())
}

// waitReady returns the published activation outcome even if the connection closes immediately afterward.
// A successful activation leaves shutdown to Serve.
func (a *Activation) waitReady() error {
	select {
	case <-a.readyCh:
		return nil
	case err := <-a.failErr:
		a.stopLifetime()
		return err
	case <-a.sess.Done():
	}
	// Synchronize with the publisher before interpreting a connection close as a failure.
	a.readyMu.Lock()
	defer a.readyMu.Unlock()
	select {
	case <-a.readyCh:
		return nil
	case err := <-a.failErr:
		a.stopLifetime()
		return err
	default:
	}
	a.stopLifetime()
	return fmt.Errorf("session closed before activation: %w", a.sess.Err())
}

// runStopCallback logs callback failures and recovers panics so shutdown can continue.
func runStopCallback(ctx context.Context, phase string, fn func(context.Context) error) {
	defer func() {
		if p := recover(); p != nil {
			LogPanic(ctx, phase, p)
		}
	}()
	if fn != nil {
		if err := InvokeLifecycle(ctx, fn); err != nil {
			registry.ComponentLogger(ctx).Error(fmt.Sprintf("Lifecycle callback %s failed: %v", phase, err), "err", err)
		}
	}
}

// publish exposes the prepared connection before the read loop admits callbacks.
func (a *Activation) publish() {
	l := a.l
	l.Runtime.Activate(registry.Activation{Wire: a.sess, Ack: a.ack, Ready: &a.ready, Stopping: &a.stopping,
		PluginID: l.PluginID, Entry: l.EntryPackage, Schemas: l.ServiceSchemas, InferSchemas: l.InferSchemas})
}
