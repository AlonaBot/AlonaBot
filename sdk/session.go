package sdk

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"sync"
	"time"

	"github.com/AlonaBot/AlonaBot/contracts/configschema"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/internal/dbhook"
)

// handshakeTimeout bounds the HELLO and HELLO_ACK exchange.
var handshakeTimeout = 10 * time.Second

const scheduleRoutePrefix = "job."

// launch holds Core-supplied settings for one component startup.
type launch struct {
	runtimeLockPath string
	inProcess       bool
	log             slog.Handler
	runtime         *componentSession
	pluginID        string
	serviceSchemas  map[string][]byte // generated service schemas, read-only within the Session
	inferSchemas    bool              // Ordinary builds infer schemas unavailable in resource overlays.
	entryPackage    string            // component's entry import path
	transport       string            // tcp or stdio
	addr            string            // Core's loopback address for TCP
	secret          []byte            // 32-byte Session secret
	digest          []byte            // verified package digest echoed in HELLO
	http            *httpListener     // optional HTTP listener for preparation and activation
}

// readLaunch validates the standalone launch environment.
func readLaunch() (launch, error) {
	l := launch{pluginID: os.Getenv(wire.EnvPluginID), transport: os.Getenv(wire.EnvTransport), addr: os.Getenv(wire.EnvCoreAddr), runtimeLockPath: os.Getenv(wire.EnvRuntimeLock)}
	var err1, err2 error
	l.secret, err1 = hex.DecodeString(os.Getenv(wire.EnvSecret))
	l.digest, err2 = hex.DecodeString(os.Getenv(wire.EnvBuildDigest))
	switch {
	case l.pluginID == "":
		return l, fmt.Errorf("missing %s (the plugin must be started by Core)", wire.EnvPluginID)
	case err1 != nil || len(l.secret) != validate.SessionSecretBytes:
		return l, fmt.Errorf("%s is not %d bytes of hex", wire.EnvSecret, validate.SessionSecretBytes)
	case err2 != nil:
		return l, fmt.Errorf("%s is not hex", wire.EnvBuildDigest)
	case l.transport != wire.TransportTCP && l.transport != wire.TransportStdio:
		return l, fmt.Errorf("%s must be tcp or stdio", wire.EnvTransport)
	}
	return l, nil
}

// dial connects to Core. With stdio, stdout carries protocol frames and logs go to stderr.
func dial(l launch) (*wire.Conn, error) {
	if l.transport == wire.TransportStdio {
		return wire.NewConn(os.Stdin, os.Stdout, closers{os.Stdin, os.Stdout}), nil
	}
	host, _, err := net.SplitHostPort(l.addr)
	if ip := net.ParseIP(host); err != nil || ip == nil || !ip.IsLoopback() {
		return nil, fmt.Errorf("%s must be a loopback address, got %q", wire.EnvCoreAddr, l.addr)
	}
	c, err := net.Dial("tcp", l.addr)
	if err != nil {
		return nil, err
	}
	return wire.NewStreamConn(c), nil
}

// closers combines multiple closers so the stdio transport can close both pipes.
type closers []io.Closer

// Close closes every member and returns their combined errors.
func (cs closers) Close() error {
	var errs []error
	for _, c := range cs {
		errs = append(errs, c.Close())
	}
	return errors.Join(errs...)
}

// sdkOffer declares this SDK's protocol version and capabilities.
var sdkOffer = validate.Offer{Major: validate.ProtocolMajor, Minor: validate.ProtocolMinor, Supported: validate.ServiceCapabilities()}

// withWatchdog closes conn after d so blocked I/O returns. Call the returned stop function when finished.
func withWatchdog(conn *wire.Conn, d time.Duration) (stop func()) {
	t := time.AfterFunc(d, func() { _ = conn.Close() })
	return func() { t.Stop() }
}

// clientHandshake authenticates with Core and returns the validated Session parameters.
func clientHandshake(conn *wire.Conn, l launch) (*pb.HelloAck, error) {
	// 1. Set the log destination and arm the watchdog for the complete HELLO exchange.
	if l.log != nil {
		l.runtime.log = l.log
	}
	stop := withWatchdog(conn, handshakeTimeout)
	defer stop()

	// 2. Send the launch identity, secret and capability offer.
	supported, required := httpOffer(l)
	hello, err := wire.ControlEnvelope(nil, 0, l.pluginID, pb.FrameKind_FRAME_KIND_HELLO, &pb.Hello{
		PluginId: l.pluginID, Secret: l.secret, SupportedMajor: sdkOffer.Major, SupportedMinor: sdkOffer.Minor,
		BuildDigest: l.digest, SupportedCapabilities: supported, RequiredCapabilities: required})
	if err != nil {
		return nil, err
	}
	if err := conn.WriteFrame(hello); err != nil {
		return nil, fmt.Errorf("send HELLO: %w", err)
	}

	// 3. Accept only a valid HELLO_ACK or an explicit rejection from Core.
	env, err := conn.ReadFrame()
	if err != nil {
		return nil, fmt.Errorf("wait for HELLO_ACK (authentication rejected or timed out): %w", err)
	}
	msg, err := validate.DecodeControl(env)
	if err != nil {
		return nil, err
	}
	switch m := msg.(type) {
	case *pb.HelloAck:
		if len(m.GetSessionId()) != 16 {
			return nil, errors.New("HELLO_ACK has an invalid session_id")
		}
		if err := wire.CheckPeer(env, m.GetSessionId(), m.GetChosenMinor(), ""); err != nil {
			return nil, fmt.Errorf("invalid HELLO_ACK: %w", err)
		}
		return m, nil
	case *pb.SessionError:
		return nil, &Error{Code: errcode.Code(validate.PublicCode(env.GetError().GetCode())), Message: "Core rejected the handshake: " + env.GetError().GetSafeMessage()}
	}
	return nil, fmt.Errorf("unexpected %s during handshake", env.GetKind())
}

// sessionFailure sends a safe preparation error to Core, closes the connection and retains the local cause.
func sessionFailure(conn *wire.Conn, sid []byte, minor uint32, pluginID string, phase pb.SessionPhase, kind pb.FrameKind, code pb.ErrorCode, safe string, cause error) error {
	env, err := wire.ControlEnvelope(sid, minor, pluginID, pb.FrameKind_FRAME_KIND_SESSION_ERROR, &pb.SessionError{FailedPhase: phase, FailedKind: kind})
	if err == nil {
		env.Error = &pb.ErrorInfo{Code: code, SafeMessage: safe}
		_ = conn.WriteFrameTimeout(env, time.Second)
	}
	_ = conn.Close()
	if cause != nil {
		return fmt.Errorf("%s: %s: %w", phase, safe, cause)
	}
	return fmt.Errorf("%s: %s", phase, safe)
}

// buildRegister projects collected declarations into REGISTER and attaches the rule descriptor to each command specification.
// Path command IDs use dot-separated command path components.
func buildRegister(reg *registration, configJSON string, configSchema []byte) *pb.Register {
	r := &pb.Register{CandidateConfigJson: configJSON, Migration: &pb.MigrationState{Mode: pb.MigrationMode_MIGRATION_MODE_NONE}}
	if len(configSchema) != 0 {
		schema, _ := configschema.Parse(configSchema) // preparation validates the generated schema; collection passes nil
		r.ConfigSchemaHash = schema.Hash()
	}

	for _, c := range reg.Commands {
		spec := c.spec
		spec.Rule = &pb.RuleDescriptor{HasCustomRule: len(c.rules) != 0}
		r.Routes = append(r.Routes, &pb.RouteDescriptor{RouteId: commandRouteID(c), Priority: c.Priority, Kind: pb.RouteKind_ROUTE_KIND_COMMAND,
			DefaultEnabled: true, RequiredPermissions: c.permission.Names(), Spec: &pb.RouteDescriptor_Command{Command: spec}})
	}
	for _, event := range reg.Events {
		r.Routes = append(r.Routes, &pb.RouteDescriptor{RouteId: event.RouteID, Priority: event.Priority, Kind: pb.RouteKind_ROUTE_KIND_EVENT,
			DefaultEnabled: true, RequiredPermissions: event.permission.Names(),
			Spec: &pb.RouteDescriptor_Event{Event: &pb.EventSpec{EventTypeFilter: []string{event.EventType.Name()}, ActionId: event.actionID, ActionSchemaVersion: event.actionVersion, HandlerMode: pb.HandlerMode_HANDLER_MODE_MANUAL, Rule: &pb.RuleDescriptor{HasCustomRule: len(event.rules) != 0}, MessageFilter: messageFilterProto(event.filter)}}})
	}
	for _, job := range reg.Schedules {
		spec := &pb.ScheduleSpec{JobId: job.JobID, Timezone: job.Timezone}
		if job.Interval != 0 {
			spec.Trigger = &pb.ScheduleSpec_IntervalMs{IntervalMs: uint64(job.Interval / time.Millisecond)}
		} else {
			spec.Trigger = &pb.ScheduleSpec_Cron{Cron: job.Cron}
		}
		r.Routes = append(r.Routes, &pb.RouteDescriptor{RouteId: scheduleRoutePrefix + job.JobID, Kind: pb.RouteKind_ROUTE_KIND_SCHEDULE,
			DefaultEnabled: true, Spec: &pb.RouteDescriptor_Schedule{Schedule: spec}})
	}
	appendHTTPRoutes(r, reg.HTTP)
	appendServiceRoutes(reg, r)
	appendToolRoutes(reg, r)
	appendSubscriptionRoutes(reg, r)
	appendHookRoutes(reg, r)
	for _, task := range reg.tasks {
		r.Routes = append(r.Routes, task.descriptor())
	}
	return r
}

// prepare validates startup configuration and runs migrations and OnStart before sending REGISTER.
// Business RPCs are unavailable during preparation. Core can reject the submitted registration.
func prepare(conn *wire.Conn, l launch, ack *pb.HelloAck, root *Plugin, reg *registration) (prepared *pb.Prepared, err error) {
	if err := checkServiceCapabilities(ack, reg); err != nil {
		return nil, err
	}
	sid, boot, minor := ack.GetSessionId(), ack.GetBootstrap(), ack.GetChosenMinor()
	l.runtime.translations.Store(&translationSession{messages: reg.messages, defaultLocale: boot.GetDefaultLocale()})
	limits := boot.GetPhaseLimits()

	// 1. Require Core's phase budgets before starting the preparation watchdog.
	if limits == nil || limits.GetConfigMs() == 0 || limits.GetMigrationMs() == 0 || limits.GetOnStartMs() == 0 || boot.GetPreparationDeadlineUnixMs() == 0 {
		return nil, sessionFailure(conn, sid, minor, l.pluginID, pb.SessionPhase_SESSION_PHASE_CONFIG, pb.FrameKind_FRAME_KIND_HELLO_ACK,
			pb.ErrorCode_ERROR_CODE_PROTOCOL_ERROR, "Bootstrap is missing phase limits or the preparation deadline", nil)
	}

	sessionLimits := boot.GetSessionLimits()
	if sessionLimits.GetMaxInflight() == 0 || sessionLimits.GetMaxPayloadBytes() == 0 || sessionLimits.GetRequestTimeoutMs() == 0 {
		return nil, sessionFailure(conn, sid, minor, l.pluginID, pb.SessionPhase_SESSION_PHASE_CONFIG, pb.FrameKind_FRAME_KIND_HELLO_ACK,
			pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "Bootstrap is missing valid session limits", nil)
	}

	// Read only the preparation result here. Leave the following ACTIVATE frame for the activation loop.
	var received *pb.Prepared
	var readErr error
	readDone := make(chan struct{})
	go func() {
		received, readErr = readPrepared(conn, l, ack)
		if readErr != nil {
			readErr = &preparationInterrupted{cause: readErr}
			l.runtime.cancel()
			_ = conn.Close()
		}
		close(readDone)
	}()
	defer func() {
		if err != nil {
			l.runtime.cancel()
			_ = conn.Close()
		}
		// Wait for the reader to exit before releasing resources or handing off the connection.
		<-readDone
		err = errors.Join(err, readErr)
	}()

	// 2. Complete the configuration callback, corrections and required-field checks before OnStart.
	preparedConfig, err := prepareComponentConfig(l, boot, root)
	if err != nil {
		failure := err.(*validate.Error) // configuration preparation supplies a protocol code and safe message
		return nil, sessionFailure(conn, sid, minor, l.pluginID, pb.SessionPhase_SESSION_PHASE_CONFIG, pb.FrameKind_FRAME_KIND_UNSPECIFIED,
			failure.Code, failure.Message, err)
	}
	root.setConfig(preparedConfig, boot.GetConfigRevision())
	l.runtime.plugin = root
	if err := root.setProfileOverrides(l.runtime.ctx, boot.GetProfileOverridesJson()); err != nil {
		return nil, sessionFailure(conn, sid, minor, l.pluginID, pb.SessionPhase_SESSION_PHASE_CONFIG, pb.FrameKind_FRAME_KIND_HELLO_ACK,
			pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "invalid profile overrides", err)
	}

	// 3. Make the database available to migrations and keep it open only if preparation succeeds.
	l.runtime.database.Begin(boot.GetDatabaseDescriptor())
	defer func() {
		if err != nil {
			err = errors.Join(err, l.runtime.database.Close())
		}
	}()
	migrationContext, cancelMigration := context.WithTimeout(l.runtime.ctx, time.Duration(limits.GetMigrationMs())*time.Millisecond)
	migration, migrationError := prepareMigrations(migrationContext, root, boot.GetDatabaseDescriptor())
	cancelMigration()
	if migrationError != nil {
		code := pb.ErrorCode_ERROR_CODE_INTERNAL
		var failure *validate.Error
		if errors.As(migrationError, &failure) {
			code = failure.Code
		}
		if errors.Is(migrationError, context.DeadlineExceeded) {
			code = pb.ErrorCode_ERROR_CODE_DEADLINE_EXCEEDED
		}
		componentLogger(l.runtime.ctx).Error(fmt.Sprintf("Plugin database migration failed: %v", migrationError), "err", migrationError)
		return nil, sessionFailure(conn, sid, minor, l.pluginID, pb.SessionPhase_SESSION_PHASE_MIGRATION, pb.FrameKind_FRAME_KIND_UNSPECIFIED,
			code, "database migration failed", migrationError)
	}

	if err := l.startHTTP(boot); err != nil {
		return nil, sessionFailure(conn, sid, minor, l.pluginID, pb.SessionPhase_SESSION_PHASE_REGISTER, pb.FrameKind_FRAME_KIND_REGISTER, pb.ErrorCode_ERROR_CODE_INTERNAL, "prepare HTTP listener failed", err)
	}

	// 4. Run OnStart within its own budget. The watchdog limits the wait even when the callback ignores ctx.
	const phase = "OnStart"
	observedAt := time.Now()
	budget := time.Duration(limits.GetOnStartMs()) * time.Millisecond
	ctx, cancel := context.WithTimeout(l.runtime.ctx, budget)
	errc := make(chan error, 1)
	l.runtime.callbacks.Add(1)
	go func() {
		defer l.runtime.callbacks.Done()
		errc <- runLifecycleCallback(ctx, phase, sid, root.onStart)
	}()
	timer := time.NewTimer(budget)
	select {
	case err := <-errc:
		timer.Stop()
		cancel()
		if err != nil {
			// Log the local callback error. Send only the safe message to Core.
			componentLogger(l.runtime.ctx).Error(fmt.Sprintf("Lifecycle callback OnStart failed: %v", err), "err", err)
			return nil, sessionFailure(conn, sid, minor, l.pluginID, pb.SessionPhase_SESSION_PHASE_ON_START, pb.FrameKind_FRAME_KIND_UNSPECIFIED,
				pb.ErrorCode_ERROR_CODE_INTERNAL, "OnStart returned an error", err)
		}
	case <-timer.C:
		contextLogger(ctx).Debug(fmt.Sprintf("Lifecycle callback %s exceeded its execution deadline", phase), "phase", phase, "outcome", "timeout",
			"observed_ns", time.Since(observedAt).Nanoseconds(), "lifecycle_session_id", hex.EncodeToString(sid))
		cancel()
		return nil, sessionFailure(conn, sid, minor, l.pluginID, pb.SessionPhase_SESSION_PHASE_ON_START, pb.FrameKind_FRAME_KIND_UNSPECIFIED,
			pb.ErrorCode_ERROR_CODE_DEADLINE_EXCEEDED, "OnStart exceeded its budget", nil)
	}

	// 5. Send the complete REGISTER within the frame limit.
	if err := checkServiceTargets(root, l.pluginID); err != nil {
		return nil, sessionFailure(conn, sid, minor, l.pluginID, pb.SessionPhase_SESSION_PHASE_REGISTER, pb.FrameKind_FRAME_KIND_REGISTER,
			pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, err.Error(), err)
	}
	registration := buildRegister(reg, string(preparedConfig.JSON), root.binding.Resources.ConfigSchema)
	for _, correction := range preparedConfig.Corrections {
		registration.ConfigCorrections = append(registration.ConfigCorrections, &pb.ConfigCorrection{
			Path: correction.Path, Reason: string(correction.Reason), OriginalJson: string(correction.Old),
		})
	}

	registration.Migration = migration
	l.reportHTTP(registration)
	regEnv, err := wire.ControlEnvelope(sid, minor, l.pluginID, pb.FrameKind_FRAME_KIND_REGISTER, registration)
	if err != nil {
		return nil, err
	}
	err = conn.WriteFrame(regEnv)
	if errors.Is(err, wire.ErrFrameTooLarge) {
		return nil, sessionFailure(conn, sid, minor, l.pluginID, pb.SessionPhase_SESSION_PHASE_REGISTER, pb.FrameKind_FRAME_KIND_REGISTER,
			pb.ErrorCode_ERROR_CODE_RESOURCE_EXHAUSTED, "registration exceeds 4 MiB", err)
	} else if err != nil {
		return nil, fmt.Errorf("send REGISTER: %w", err)
	}

	// 6. Wait for Core's preparation result within the remaining budget.
	deadline := time.UnixMilli(boot.GetPreparationDeadlineUnixMs())
	stop := withWatchdog(conn, time.Until(deadline))
	defer stop()
	<-readDone
	return received, nil
}

// runLifecycleCallback measures actual user callback time and logs its outcome in the executing goroutine.
func runLifecycleCallback(ctx context.Context, phase string, sid []byte, callback func(context.Context) error) (err error) {
	if callback == nil {
		contextLogger(ctx).Debug(fmt.Sprintf("Skipped lifecycle callback %s because no handler is registered", phase), "phase", phase, "executed", false,
			"outcome", "not_executed", "lifecycle_session_id", hex.EncodeToString(sid))
		return nil
	}

	startedAt := time.Now()
	defer func() {
		elapsed := time.Since(startedAt)
		outcome := "success"
		if p := recover(); p != nil {
			logPanic(ctx, phase, p)
			err = fmt.Errorf("%s panic: %v", phase, p)
			outcome = "panic"
		} else if err != nil {
			outcome = "error"
		}
		attrs := []any{"phase", phase, "executed", true, "duration_ns", elapsed.Nanoseconds(), "outcome", outcome,
			"lifecycle_session_id", hex.EncodeToString(sid)}
		if err != nil {
			attrs = append(attrs, "err", err)
		}
		message := fmt.Sprintf("Lifecycle callback %s completed in %s", phase, elapsed.Round(time.Microsecond))
		if err != nil {
			message = fmt.Sprintf("Lifecycle callback %s failed after %s: %v", phase, elapsed.Round(time.Microsecond), err)
		}
		contextLogger(ctx).Debug(message, attrs...)
	}()
	return invokeLifecycle(ctx, callback)
}

// preparationInterrupted wraps a connection failure that canceled preparation.
type preparationInterrupted struct{ cause error }

// Error returns the underlying connection error's text.
func (e *preparationInterrupted) Error() string { return e.cause.Error() }

// Unwrap returns the original failure.
func (e *preparationInterrupted) Unwrap() error { return e.cause }

// Is lets callers recognize the interruption as context.Canceled.
func (e *preparationInterrupted) Is(target error) bool { return target == context.Canceled }

// readPrepared verifies Core's identity and returns PREPARED. It closes conn on peer mismatch or explicit rejection.
func readPrepared(conn *wire.Conn, l launch, ack *pb.HelloAck) (*pb.Prepared, error) {
	env, err := conn.ReadFrame()
	if err != nil {
		return nil, fmt.Errorf("wait for PREPARED: %w", err)
	}
	if err := wire.CheckPeer(env, ack.GetSessionId(), ack.GetChosenMinor(), ""); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("invalid frame during preparation: %w", err)
	}
	msg, err := validate.DecodeControl(env)
	if err != nil {
		return nil, err
	}
	switch m := msg.(type) {
	case *pb.Prepared:
		return m, nil
	case *pb.SessionError:
		_ = conn.Close()
		return nil, &Error{Code: errcode.Code(validate.PublicCode(env.GetError().GetCode())), Message: "Core rejected the registration: " + env.GetError().GetSafeMessage()}
	}
	return nil, fmt.Errorf("unexpected %s during preparation", env.GetKind())
}

// prepareMigrations returns the migration state or a failure. A timed-out callback stays tracked until it returns.
func prepareMigrations(ctx context.Context, root *Plugin, descriptor *pb.DatabaseDescriptor) (*pb.MigrationState, error) {
	// 1. Track the worker until it returns, even if the caller stops waiting.
	// In-process cleanup waits for that completion before releasing the runtime lock.
	type result struct {
		state *pb.MigrationState
		err   error
	}
	completed := make(chan result, 1) // buffered so the callback can report completion after the waiter exits
	runtime := componentFor(ctx)
	runtime.callbacks.Add(1)
	go func() {
		defer runtime.callbacks.Done()
		defer enterComponentLog(ctx)()
		defer func() {
			if p := recover(); p != nil {
				logPanic(ctx, "migration", p)
				completed <- result{err: fmt.Errorf("migration panic: %v", p)}
			}
		}()

		// 2. Check the registered mode and database backend against Core's descriptor.
		migrators := dbhook.Migrators(root)
		if len(migrators) > 1 {
			completed <- result{err: &validate.Error{Code: pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, Message: "plugin has multiple migration registrations"}}
			return
		}
		mode := pb.MigrationMode_MIGRATION_MODE_NONE
		if len(migrators) != 0 {
			mode = migrators[0].Mode
		}

		// In-process development can discover the mode from registration when Core supplies none.
		discover := runtime.inProcess && descriptor.GetMigrationMode() == pb.MigrationMode_MIGRATION_MODE_UNSPECIFIED
		if !discover && mode != descriptor.GetMigrationMode() {
			completed <- result{err: &validate.Error{Code: pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, Message: fmt.Sprintf("registered migration mode %s does not match manifest mode %s", mode, descriptor.GetMigrationMode())}}
			return
		}
		if descriptor.GetBackend() == pb.DatabaseBackend_DATABASE_BACKEND_NONE && mode != pb.MigrationMode_MIGRATION_MODE_NONE {
			completed <- result{err: &validate.Error{Code: pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, Message: "database migrations require a database backend"}}
			return
		}

		// 3. Reuse the recorded migration IDs on resume or run the declared migrator.
		if descriptor.GetActivationReason() == pb.ActivationReason_ACTIVATION_REASON_RESUME {
			completed <- result{state: &pb.MigrationState{Mode: mode, CompletedMigrationIds: append([]uint32(nil), descriptor.GetAppliedMigrationIds()...)}}
			return
		}
		if len(migrators) == 0 {
			completed <- result{state: &pb.MigrationState{Mode: pb.MigrationMode_MIGRATION_MODE_NONE}}
			return
		}
		state, err := migrators[0].Run(ctx)
		completed <- result{state: state, err: err}
	}()

	// 4. Return the result only while the migration context remains active.
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case result := <-completed:
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return result.state, result.err
	}
}

// streamTarget identifies the full edit target, distinguishing absent from explicit thread IDs.
type streamTarget struct {
	adapter, instance, account, chat, thread string
	hasThread                                bool
}

// streamThrottle serializes edits to one target. The token holder has sole access to last.
type streamThrottle struct {
	token chan struct{}
	last  time.Time
}

var streamSessions = struct {
	sync.Mutex
	targets map[*wire.Session]map[streamTarget]*streamThrottle
}{targets: make(map[*wire.Session]map[streamTarget]*streamThrottle)}

// sessionStreamThrottle shares edit timing for an exact target and drops the Session's entries when it closes.
func sessionStreamThrottle(session *wire.Session, target *pb.Target) *streamThrottle {
	key := streamTarget{target.AdapterId, target.AdapterInstanceId, target.AccountId, target.ChatId, target.GetThreadId(), target.ThreadId != nil}
	streamSessions.Lock()
	defer streamSessions.Unlock()
	targets := streamSessions.targets[session]
	if targets == nil {
		targets = make(map[streamTarget]*streamThrottle)
		streamSessions.targets[session] = targets
		// One cleanup goroutine covers all targets in this Session.
		go func() {
			<-session.Done()
			streamSessions.Lock()
			delete(streamSessions.targets, session)
			streamSessions.Unlock()
		}()
	}
	throttle := targets[key]
	if throttle == nil {
		throttle = &streamThrottle{token: make(chan struct{}, 1)}
		throttle.token <- struct{}{}
		targets[key] = throttle
	}
	return throttle
}

// acquire reserves the edit token. With wait false, a busy or early attempt returns false so the caller can buffer its text.
func (s *streamThrottle) acquire(ctx context.Context, done <-chan struct{}, wait bool) (bool, error) {
	// 1. Reserve exclusive access to the target, or leave the text buffered if this flush may skip.
	if wait {
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-done:
			return false, errcode.FailedPrecondition.New("plugin session has stopped")
		case <-s.token:
		}
	} else {
		select {
		case <-s.token:
		default:
			return false, nil
		}
	}

	// 2. Recheck the lifetime after taking the token since it can become ready at the same time as cancellation.
	release := func() { s.token <- struct{}{} }
	if err := ctx.Err(); err != nil {
		release()
		return false, err
	}
	select {
	case <-done:
		release()
		return false, errcode.FailedPrecondition.New("plugin session has stopped")
	default:
	}

	// 3. Hold the token while waiting out the edit interval so concurrent streams cannot overtake this edit.
	if remaining := time.Until(s.last.Add(streamEditInterval)); remaining > 0 {
		if !wait {
			release()
			return false, nil
		}
		timer := time.NewTimer(remaining)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			release()
			return false, ctx.Err()
		case <-done:
			release()
			return false, errcode.FailedPrecondition.New("plugin session has stopped")
		case <-timer.C:
		}
	}
	return true, nil
}

// release returns the edit token and records the completion time.
func (s *streamThrottle) release() {
	// Measure from RPC completion so slow edits do not shorten the next interval.
	s.last = time.Now()
	s.token <- struct{}{}
}
