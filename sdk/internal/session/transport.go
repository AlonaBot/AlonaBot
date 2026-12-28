package session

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

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/shared/inproc"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
)

// Launch holds Core-supplied settings for one component startup.
type Launch struct {
	RuntimeLockPath string
	InProcess       bool
	Log             slog.Handler
	Runtime         *Runtime
	PluginID        string
	ServiceSchemas  map[string][]byte // generated service schemas, read-only within the Session
	InferSchemas    bool              // Ordinary builds infer schemas unavailable in resource overlays.
	EntryPackage    string            // component's entry import path
	Transport       string            // tcp or stdio
	Addr            string            // Core's loopback address for TCP
	Secret          []byte            // 32-byte Session secret
	Digest          []byte            // verified package digest echoed in HELLO
	HTTP            *HTTPListener     // optional HTTP listener for preparation and activation
}

// ReadLaunch validates the standalone launch environment.
func ReadLaunch() (Launch, error) {
	l := Launch{PluginID: os.Getenv(wire.EnvPluginID), Transport: os.Getenv(wire.EnvTransport), Addr: os.Getenv(wire.EnvCoreAddr), RuntimeLockPath: os.Getenv(wire.EnvRuntimeLock)}
	var err1, err2 error
	l.Secret, err1 = hex.DecodeString(os.Getenv(wire.EnvSecret))
	l.Digest, err2 = hex.DecodeString(os.Getenv(wire.EnvBuildDigest))
	switch {
	case l.PluginID == "":
		return l, fmt.Errorf("missing %s (the plugin must be started by Core)", wire.EnvPluginID)
	case err1 != nil || len(l.Secret) != validate.SessionSecretBytes:
		return l, fmt.Errorf("%s is not %d bytes of hex", wire.EnvSecret, validate.SessionSecretBytes)
	case err2 != nil:
		return l, fmt.Errorf("%s is not hex", wire.EnvBuildDigest)
	case l.Transport != wire.TransportTCP && l.Transport != wire.TransportStdio:
		return l, fmt.Errorf("%s must be tcp or stdio", wire.EnvTransport)
	}
	return l, nil
}

// InProcessLaunch builds TCP launch settings from Core's in-process parameters.
func InProcessLaunch(l *inproc.Launch) (Launch, error) {
	if l == nil {
		return Launch{}, errors.New("in-process launch is nil")
	}
	return Launch{PluginID: l.PluginID, Transport: wire.TransportTCP, Addr: l.Addr, Secret: l.Secret, Digest: l.BuildDigest, RuntimeLockPath: l.RuntimeLockPath, Log: l.Log, InProcess: true}, nil
}

// Dial connects to Core. With stdio, stdout carries protocol frames and logs go to stderr.
func Dial(l Launch) (*wire.Conn, error) {
	if l.Transport == wire.TransportStdio {
		return wire.NewConn(os.Stdin, os.Stdout, closers{os.Stdin, os.Stdout}), nil
	}
	host, _, err := net.SplitHostPort(l.Addr)
	if ip := net.ParseIP(host); err != nil || ip == nil || !ip.IsLoopback() {
		return nil, fmt.Errorf("%s must be a loopback address, got %q", wire.EnvCoreAddr, l.Addr)
	}
	c, err := net.Dial("tcp", l.Addr)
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

// WithWatchdog closes conn after d so blocked I/O returns. Call the returned stop function when finished.
func WithWatchdog(conn *wire.Conn, d time.Duration) (stop func()) {
	t := time.AfterFunc(d, func() { _ = conn.Close() })
	return func() { t.Stop() }
}

// ClientHandshake authenticates with Core and returns the validated Session parameters.
func ClientHandshake(conn *wire.Conn, l Launch) (*pb.HelloAck, error) {
	// 1. Set the log destination and arm the watchdog for the complete HELLO exchange.
	if l.Log != nil {
		l.Runtime.Log = l.Log
	}
	stop := WithWatchdog(conn, HandshakeTimeout)
	defer stop()

	// 2. Send the launch identity, secret and capability offer.
	supported, required := httpOffer(l)
	hello, err := wire.ControlEnvelope(nil, 0, l.PluginID, pb.FrameKind_FRAME_KIND_HELLO, &pb.Hello{
		PluginId: l.PluginID, Secret: l.Secret, SupportedMajor: sdkOffer.Major, SupportedMinor: sdkOffer.Minor,
		BuildDigest: l.Digest, SupportedCapabilities: supported, RequiredCapabilities: required})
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
		return nil, &errcode.Error{Code: errcode.Code(validate.PublicCode(env.GetError().GetCode())), Message: "Core rejected the handshake: " + env.GetError().GetSafeMessage()}
	}
	return nil, fmt.Errorf("unexpected %s during handshake", env.GetKind())
}

// SessionFailure sends a safe preparation error to Core, closes the connection and retains the local cause.
func SessionFailure(conn *wire.Conn, sid []byte, minor uint32, pluginID string, phase pb.SessionPhase, kind pb.FrameKind, code pb.ErrorCode, safe string, cause error) error {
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

// PreparationInterrupted wraps a connection failure that canceled preparation.
type PreparationInterrupted struct{ Cause error }

// Error returns the underlying connection error's text.
func (e *PreparationInterrupted) Error() string { return e.Cause.Error() }

// Unwrap returns the original failure.
func (e *PreparationInterrupted) Unwrap() error { return e.Cause }

// Is lets callers recognize the interruption as context.Canceled.
func (e *PreparationInterrupted) Is(target error) bool { return target == context.Canceled }

// ReadPrepared verifies Core's identity and waits for PREPARED. It closes conn on peer mismatch or explicit rejection.
func ReadPrepared(conn *wire.Conn, ack *pb.HelloAck) error {
	env, err := conn.ReadFrame()
	if err != nil {
		return fmt.Errorf("wait for PREPARED: %w", err)
	}
	if err := wire.CheckPeer(env, ack.GetSessionId(), ack.GetChosenMinor(), ""); err != nil {
		_ = conn.Close()
		return fmt.Errorf("invalid frame during preparation: %w", err)
	}
	msg, err := validate.DecodeControl(env)
	if err != nil {
		return err
	}
	switch msg.(type) {
	case *pb.Prepared:
		return nil
	case *pb.SessionError:
		_ = conn.Close()
		return &errcode.Error{Code: errcode.Code(validate.PublicCode(env.GetError().GetCode())), Message: "Core rejected the registration: " + env.GetError().GetSafeMessage()}
	}
	return fmt.Errorf("unexpected %s during preparation", env.GetKind())
}

// RunLifecycleCallback measures actual user callback time and logs its outcome in the executing goroutine.
func RunLifecycleCallback(ctx context.Context, phase string, sid []byte, callback func(context.Context) error) (err error) {
	if callback == nil {
		registry.Logger(ctx).Debug(fmt.Sprintf("Skipped lifecycle callback %s because no handler is registered", phase), "phase", phase, "executed", false,
			"outcome", "not_executed", "lifecycle_session_id", hex.EncodeToString(sid))
		return nil
	}

	startedAt := time.Now()
	defer func() {
		elapsed := time.Since(startedAt)
		outcome := "success"
		if p := recover(); p != nil {
			LogPanic(ctx, phase, p)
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
		registry.Logger(ctx).Debug(message, attrs...)
	}()
	return InvokeLifecycle(ctx, callback)
}

// InvokeLifecycle routes logs from a lifecycle callback through the component's destination.
func InvokeLifecycle(ctx context.Context, fn func(context.Context) error) error {
	ctx, leave := EnterComponentLog(ctx)
	defer leave()
	return fn(ctx)
}

// streamTarget identifies the full edit target, distinguishing absent from explicit thread IDs.
type streamTarget struct {
	adapter, instance, account, chat, thread string
	hasThread                                bool
}

// StreamThrottle serializes edits to one target. The token holder has sole access to last.
type StreamThrottle struct {
	token chan struct{}
	last  time.Time
}

var streamSessions = struct {
	sync.Mutex
	targets map[*wire.Session]map[streamTarget]*StreamThrottle
}{targets: make(map[*wire.Session]map[streamTarget]*StreamThrottle)}

// StreamThrottleFor shares edit timing for an exact target and drops the Session's entries when it closes.
func StreamThrottleFor(sess *wire.Session, target *pb.Target) *StreamThrottle {
	key := streamTarget{target.AdapterId, target.AdapterInstanceId, target.AccountId, target.ChatId, target.GetThreadId(), target.ThreadId != nil}
	streamSessions.Lock()
	defer streamSessions.Unlock()
	targets := streamSessions.targets[sess]
	if targets == nil {
		targets = make(map[streamTarget]*StreamThrottle)
		streamSessions.targets[sess] = targets
		// One cleanup goroutine covers all targets in this Session.
		go func() {
			<-sess.Done()
			streamSessions.Lock()
			delete(streamSessions.targets, sess)
			streamSessions.Unlock()
		}()
	}
	throttle := targets[key]
	if throttle == nil {
		throttle = &StreamThrottle{token: make(chan struct{}, 1)}
		throttle.token <- struct{}{}
		targets[key] = throttle
	}
	return throttle
}

// Acquire reserves the edit token. With wait false, a busy or early attempt returns false so the caller can buffer its text.
func (s *StreamThrottle) Acquire(ctx context.Context, done <-chan struct{}, wait bool, interval time.Duration) (bool, error) {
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
	if remaining := time.Until(s.last.Add(interval)); remaining > 0 {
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

// Release returns the edit token and records the completion time.
func (s *StreamThrottle) Release() {
	// Measure from RPC completion so slow edits do not shorten the next interval.
	s.last = time.Now()
	s.token <- struct{}{}
}
