package sdk

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/internal/dbhook"
	"github.com/AlonaBot/AlonaBot/sdk/internal/expr"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
	"github.com/AlonaBot/AlonaBot/sdk/internal/session"
)

const scheduleRoutePrefix = "job."

// buildRegister projects collected declarations into REGISTER and attaches the rule descriptor to each command specification.
// Path command IDs use dot-separated command path components.
func buildRegister(reg *registration, configJSON string, schemaHash []byte) *pb.Register {
	r := &pb.Register{CandidateConfigJson: configJSON, Migration: &pb.MigrationState{Mode: pb.MigrationMode_MIGRATION_MODE_NONE}}
	r.ConfigSchemaHash = schemaHash

	for _, c := range reg.Commands {
		spec := c.spec
		spec.Rule = &pb.RuleDescriptor{HasCustomRule: len(c.rules) != 0}
		r.Routes = append(r.Routes, &pb.RouteDescriptor{RouteId: commandRouteID(c), Priority: c.Priority, Kind: pb.RouteKind_ROUTE_KIND_COMMAND,
			DefaultEnabled: true, Permission: expr.Tree(c.permission), Spec: &pb.RouteDescriptor_Command{Command: spec}})
	}
	for _, event := range reg.Events {
		var required *pb.Permission
		if !event.account {
			required = expr.Tree(event.permission)
		}
		r.Routes = append(r.Routes, &pb.RouteDescriptor{RouteId: event.RouteID, Priority: event.Priority, Kind: pb.RouteKind_ROUTE_KIND_EVENT,
			DefaultEnabled: true, Permission: required,
			Spec: &pb.RouteDescriptor_Event{Event: &pb.EventSpec{Account: event.account, EventTypeFilter: []string{event.EventType.Name()}, ActionId: event.actionID, ActionSchemaVersion: event.actionVersion, HandlerMode: pb.HandlerMode_HANDLER_MODE_MANUAL, Rule: &pb.RuleDescriptor{HasCustomRule: len(event.rules) != 0}, MessageFilter: messageFilterProto(event.filter)}}})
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
	session.AppendHTTPRoutes(r, reg.HTTP)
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
func prepare(conn *wire.Conn, l session.Launch, ack *pb.HelloAck, root *Plugin, reg *registration) (err error) {
	if err := checkServiceCapabilities(ack, reg); err != nil {
		return err
	}
	sid, boot, minor := ack.GetSessionId(), ack.GetBootstrap(), ack.GetChosenMinor()
	l.Runtime.Translations.Store(&registry.Translations{Messages: reg.messages, DefaultLocale: boot.GetDefaultLocale()})
	limits := boot.GetPhaseLimits()

	// 1. Require Core's phase budgets before starting the preparation watchdog.
	if limits == nil || limits.GetConfigMs() == 0 || limits.GetMigrationMs() == 0 || limits.GetOnStartMs() == 0 || boot.GetPreparationDeadlineUnixMs() == 0 {
		return session.SessionFailure(conn, sid, minor, l.PluginID, pb.SessionPhase_SESSION_PHASE_CONFIG, pb.FrameKind_FRAME_KIND_HELLO_ACK,
			pb.ErrorCode_ERROR_CODE_PROTOCOL_ERROR, "Bootstrap is missing phase limits or the preparation deadline", nil)
	}

	sessionLimits := boot.GetSessionLimits()
	if sessionLimits.GetMaxInflight() == 0 || sessionLimits.GetMaxPayloadBytes() == 0 || sessionLimits.GetRequestTimeoutMs() == 0 {
		return session.SessionFailure(conn, sid, minor, l.PluginID, pb.SessionPhase_SESSION_PHASE_CONFIG, pb.FrameKind_FRAME_KIND_HELLO_ACK,
			pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "Bootstrap is missing valid session limits", nil)
	}

	// Read only the preparation result here. Leave the following ACTIVATE frame for the activation loop.
	var readErr error
	readDone := make(chan struct{})
	go func() {
		readErr = session.ReadPrepared(conn, ack)
		if readErr != nil {
			readErr = &session.PreparationInterrupted{Cause: readErr}
			l.Runtime.Cancel()
			_ = conn.Close()
		}
		close(readDone)
	}()
	defer func() {
		if err != nil {
			l.Runtime.Cancel()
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
		return session.SessionFailure(conn, sid, minor, l.PluginID, pb.SessionPhase_SESSION_PHASE_CONFIG, pb.FrameKind_FRAME_KIND_UNSPECIFIED,
			failure.Code, failure.Message, err)
	}
	root.setConfig(preparedConfig, boot.GetConfigRevision())
	l.Runtime.BindProfiles(&root.configState)
	if err := root.setProfileOverrides(l.Runtime.Ctx(), boot.GetProfileOverridesJson(), boot.GetConfigPresets()); err != nil {
		return session.SessionFailure(conn, sid, minor, l.PluginID, pb.SessionPhase_SESSION_PHASE_CONFIG, pb.FrameKind_FRAME_KIND_HELLO_ACK,
			pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "invalid profile overrides", err)
	}

	// 3. Make the database available to migrations and keep it open only if preparation succeeds.
	l.Runtime.Database().Begin(boot.GetDatabaseDescriptor())
	defer func() {
		if err != nil {
			err = errors.Join(err, l.Runtime.Database().Close())
		}
	}()
	migrationContext, cancelMigration := context.WithTimeout(l.Runtime.Ctx(), time.Duration(limits.GetMigrationMs())*time.Millisecond)
	migration, migrationError := prepareMigrations(migrationContext, l.Runtime, root, boot.GetDatabaseDescriptor())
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
		registry.ComponentLogger(l.Runtime.Ctx()).Error(fmt.Sprintf("Plugin database migration failed: %v", migrationError), "err", migrationError)
		return session.SessionFailure(conn, sid, minor, l.PluginID, pb.SessionPhase_SESSION_PHASE_MIGRATION, pb.FrameKind_FRAME_KIND_UNSPECIFIED,
			code, "database migration failed", migrationError)
	}

	if err := l.StartHTTP(boot); err != nil {
		return session.SessionFailure(conn, sid, minor, l.PluginID, pb.SessionPhase_SESSION_PHASE_REGISTER, pb.FrameKind_FRAME_KIND_REGISTER, pb.ErrorCode_ERROR_CODE_INTERNAL, "prepare HTTP listener failed", err)
	}

	// 4. Run OnStart within its own budget. The watchdog limits the wait even when the callback ignores ctx.
	const phase = "OnStart"
	observedAt := time.Now()
	budget := time.Duration(limits.GetOnStartMs()) * time.Millisecond
	ctx, cancel := context.WithTimeout(l.Runtime.Ctx(), budget)
	errc := make(chan error, 1)
	l.Runtime.AddCallback()
	go func() {
		defer l.Runtime.EndCallback()
		errc <- session.RunLifecycleCallback(ctx, phase, sid, root.onStart)
	}()
	timer := time.NewTimer(budget)
	select {
	case err := <-errc:
		timer.Stop()
		cancel()
		if err != nil {
			// Log the local callback error. Send only the safe message to Core.
			registry.ComponentLogger(l.Runtime.Ctx()).Error(fmt.Sprintf("Lifecycle callback OnStart failed: %v", err), "err", err)
			return session.SessionFailure(conn, sid, minor, l.PluginID, pb.SessionPhase_SESSION_PHASE_ON_START, pb.FrameKind_FRAME_KIND_UNSPECIFIED,
				pb.ErrorCode_ERROR_CODE_INTERNAL, "OnStart returned an error", err)
		}
	case <-timer.C:
		registry.Logger(ctx).Debug(fmt.Sprintf("Lifecycle callback %s exceeded its execution deadline", phase), "phase", phase, "outcome", "timeout",
			"observed_ns", time.Since(observedAt).Nanoseconds(), "lifecycle_session_id", hex.EncodeToString(sid))
		cancel()
		return session.SessionFailure(conn, sid, minor, l.PluginID, pb.SessionPhase_SESSION_PHASE_ON_START, pb.FrameKind_FRAME_KIND_UNSPECIFIED,
			pb.ErrorCode_ERROR_CODE_DEADLINE_EXCEEDED, "OnStart exceeded its budget", nil)
	}

	// 5. Send the complete REGISTER within the frame limit.
	if err := checkServiceTargets(root, l.PluginID); err != nil {
		return session.SessionFailure(conn, sid, minor, l.PluginID, pb.SessionPhase_SESSION_PHASE_REGISTER, pb.FrameKind_FRAME_KIND_REGISTER,
			pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, err.Error(), err)
	}
	registration := buildRegister(reg, string(preparedConfig.JSON), root.configSchemaHash())
	for _, correction := range preparedConfig.Corrections {
		registration.ConfigCorrections = append(registration.ConfigCorrections, &pb.ConfigCorrection{
			Path: correction.Path, Reason: string(correction.Reason), OriginalJson: string(correction.Old),
		})
	}

	registration.Migration = migration
	l.ReportHTTP(registration)
	regEnv, err := wire.ControlEnvelope(sid, minor, l.PluginID, pb.FrameKind_FRAME_KIND_REGISTER, registration)
	if err != nil {
		return err
	}
	err = conn.WriteFrame(regEnv)
	if errors.Is(err, wire.ErrFrameTooLarge) {
		return session.SessionFailure(conn, sid, minor, l.PluginID, pb.SessionPhase_SESSION_PHASE_REGISTER, pb.FrameKind_FRAME_KIND_REGISTER,
			pb.ErrorCode_ERROR_CODE_RESOURCE_EXHAUSTED, "registration exceeds 4 MiB", err)
	} else if err != nil {
		return fmt.Errorf("send REGISTER: %w", err)
	}

	// 6. Wait for Core's preparation result within the remaining budget.
	deadline := time.UnixMilli(boot.GetPreparationDeadlineUnixMs())
	stop := session.WithWatchdog(conn, time.Until(deadline))
	defer stop()
	<-readDone
	return nil
}

// activate starts the prepared Session and waits for activation to succeed.
// On failure it returns an error and closes the database. On success, session.Serve owns the stop path.
func activate(conn *wire.Conn, l session.Launch, ack *pb.HelloAck, root *Plugin, reg *registration) (sess *wire.Session, active *session.Activation, err error) {
	defer func() {
		if err != nil {
			err = errors.Join(err, l.Runtime.Database().Close())
		}
	}()
	return session.StartActivation(conn, session.StartOptions{
		Launch:      l,
		Ack:         ack,
		OnReady:     root.onReady,
		ReadyConfig: root.configState.Load().raw,
		OnActivated: root.onActivated,
		OnSleep:     root.onSleep,
		OnStop:      root.onStop,
		Handler:     func(lifetime context.Context) wire.Handler { return businessHandler(reg, lifetime) },
		SubPlugins:  reg.subPlugins,
		Event:       func(a *session.Activation) func(*pb.Envelope, func()) { return subscriptionEvents(a, reg) },
	})
}

// checkServiceCapabilities rejects registered services that need a version 1 capability Core did not negotiate.
func checkServiceCapabilities(ack *pb.HelloAck, reg *registration) error {
	for _, service := range reg.services {
		required := []string{}
		spec := service.Descriptor.GetService()
		if spec.GetReentrant() {
			required = append(required, validate.CapabilityServiceReentrant)
		}
		if spec.GetDeltaSchemaId() != "" {
			required = append(required, validate.CapabilityServiceStream)
		}
		for _, name := range required {
			supported := false
			for _, capability := range ack.GetCapabilityIntersection() {
				if capability.GetName() == name && capability.GetVersion() == 1 {
					supported = true
				}
			}
			if !supported {
				return errcode.Unsupported.Errorf("protocol capability %s@1 is not negotiated", name)
			}
		}
	}
	return nil
}

// prepareMigrations returns the migration state or a failure. A timed-out callback stays tracked until it returns.
func prepareMigrations(ctx context.Context, runtime *session.Runtime, root *Plugin, descriptor *pb.DatabaseDescriptor) (*pb.MigrationState, error) {
	// 1. Track the worker until it returns, even if the caller stops waiting.
	// In-process cleanup waits for that completion before releasing the runtime lock.
	type result struct {
		state *pb.MigrationState
		err   error
	}
	completed := make(chan result, 1) // buffered so the callback can report completion after the waiter exits
	runtime.AddCallback()
	go func() {
		defer runtime.EndCallback()
		ctx, leave := session.EnterComponentLog(ctx)
		defer leave()
		defer func() {
			if p := recover(); p != nil {
				session.LogPanic(ctx, "migration", p)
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
		discover := runtime.InProcess && descriptor.GetMigrationMode() == pb.MigrationMode_MIGRATION_MODE_UNSPECIFIED
		if !discover && mode != descriptor.GetMigrationMode() {
			completed <- result{err: &validate.Error{Code: pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, Message: fmt.Sprintf("registered migration mode %s does not match manifest mode %s", mode, descriptor.GetMigrationMode())}}
			return
		}
		if descriptor.GetBackend() == pb.DatabaseBackend_DATABASE_BACKEND_NONE && mode != pb.MigrationMode_MIGRATION_MODE_NONE {
			completed <- result{err: &validate.Error{Code: pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, Message: "database migrations require a database backend"}}
			return
		}

		// 3. In-process development can add versioned steps between starts of the same database.
		checkLedger := discover && mode == pb.MigrationMode_MIGRATION_MODE_VERSIONED
		if descriptor.GetActivationReason() == pb.ActivationReason_ACTIVATION_REASON_RESUME && !checkLedger {
			completed <- result{state: &pb.MigrationState{Mode: mode}}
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
