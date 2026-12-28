// Package adapterruntime serves bound AlonaBot adapters over the Core wire
// protocol, managing account lifecycles, delivery, actions and media reads.
package adapterruntime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/AlonaBot/AlonaBot/contracts/adapterops"
	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/shared/componentresources"
	"github.com/AlonaBot/AlonaBot/internal/shared/inproc"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
	"github.com/AlonaBot/AlonaBot/sdk/config"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/internal/adapteremit"
	adapter "github.com/AlonaBot/AlonaBot/sdk/internal/adapterhost"
	"github.com/AlonaBot/AlonaBot/sdk/internal/adapterhttp"
	"github.com/AlonaBot/AlonaBot/sdk/internal/convert"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
	"github.com/AlonaBot/AlonaBot/sdk/internal/session"
	"github.com/AlonaBot/AlonaBot/sdk/message"
	"google.golang.org/protobuf/proto"
)

// Binding lets the runtime serve a typed adapter without importing the public
// builder. Its declarations and dispatch tables must come from one registry
// snapshot for the lifetime of a Session.
type Binding interface {
	registry.AdapterDispatchSource[adapter.Instance]
	Owner() any
	Start(context.Context, adapter.StartRequest, adapter.Core) (adapter.Instance, error)
	Action(adapter.Instance, context.Context, string, string, uint32, json.RawMessage) (json.RawMessage, *errcode.Error)
}

// ConfigHost bridges plugin-level configuration and hot-update handling into
// an adapter Session without depending on the root sdk package.
type ConfigHost interface {
	BindAndFreeze(binding componentresources.Binding) error
	Prepare(l session.Launch, boot *pb.Bootstrap) (registry.PreparedConfig, []byte, error)
	SetProfileOverrides(ctx context.Context, overridesJSON string) error
	HandleConfig(ctx context.Context, in *wire.Inbound) wire.Response
	HandleProfileOverrides(ctx context.Context, in *wire.Inbound) wire.Response
	AdapterConfigSchema() []byte
}

// runtime ensures Start and Stop do not run together for one instance.
// It releases the shared state lock before calling the platform. The Session
// must activate before an account can send requests to Core. Stopping one
// instance blocks its delivery without stopping the other accounts.
type runtime struct {
	fixture    *inproc.AdapterFixture
	activation *session.Activation // published before Session.Start; gates outgoing calls
	adapter    Binding
	descriptor *convert.Descriptor
	// protocolDescriptor is the protobuf declaration sent to Core at registration.
	// Instance capability queries read the same declaration rather than the mutable builder.
	protocolDescriptor *pb.AdapterDescriptor
	config             ConfigHost
	mu                 sync.Mutex // guards instance registration, state and config
	stopping           bool       // set with the stop snapshot to prevent pending starts
	instances          map[string]*entry
	session            *wire.Session // set before Session.Start and immutable afterward
}

// entry holds a single instance's state and config for redacting platform errors.
// runtime.mu guards busy, config, instance, capabilities and core.
type entry struct {
	lifecycle    sync.Mutex // serializes Start and Stop for this instance
	busy         bool       // true while starting or stopping
	config       []byte     // copy kept for redaction; clear on failed start or successful stop
	instance     adapter.Instance
	capabilities []*pb.Capability // immutable after publication; fixtures can supply explicit capabilities
	core         *coreClient
}

type coreClient struct {
	runtime     *runtime
	instanceID  string
	generation  uint64                 // Startup generation carried by requests for this particular instance.
	account     atomic.Pointer[string] // verified before the instance start response
	stopped     atomic.Bool            // latched when stopping or reporting failure so no new delivery can start
	commandSync sync.Mutex             // held until the menu callback actually returns, even after RPC expiry
	connection  sync.Mutex             // orders connection reports with the start response
	reconnect   *pb.ErrorInfo          // last connection error Core knows or will learn at startup; guarded by connection
}

// RunProcess reads the standalone launch environment and starts an adapter with its bound resources.
func RunProcess(a Binding, binding componentresources.Binding, newConfigHost func(owner any) ConfigHost) error {
	session.SetupLogging()
	l, err := session.ReadLaunch()
	if err != nil {
		return err
	}
	return RunSession(a, l, binding, nil, newConfigHost)
}

// RunSession freezes the adapter declarations and serves instance requests until the Session stops.
// Invalid declarations are reported over an authenticated connection before runtime preparation.
func RunSession(a Binding, l session.Launch, binding componentresources.Binding, fixture *inproc.AdapterFixture, newConfigHost func(owner any) ConfigHost) (err error) {
	// 1. Validate and encode the Session's declarations without starting any services.
	// On failure, authenticate only to report the error to Core.
	if fixture != nil && fixture.Declarations != nil {
		registry.SetAdapterFixtureDeclarations(a, fixture.Declarations)
	}
	descriptor, err := registry.FreezeAdapter(a)
	if err := errors.Join(err, binding.Resources.Err); err != nil {
		return reportDescriptorFailure(l, err)
	}

	encodedDescriptor, err := convert.DescriptorToProto(descriptor)
	if err != nil {
		return reportDescriptorFailure(l, err)
	}

	// 2. Reserve the runtime and bind the adapter's own configuration and HTTP routes.
	// Release the resources opened here if later preparation fails.
	lock, err := session.AcquireRuntimeLock(l.RuntimeLockPath)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, lock.Unlock()) }()
	l.Runtime = session.NewRuntime(l.InProcess)
	defer func() { err = errors.Join(err, l.Runtime.Close()) }()

	// Reuse the configuration registered by the adapter so Start reads the same values.
	owner := a.Owner()
	configuration := newConfigHost(owner)

	httpRoutes, err := adapterhttp.Collect(owner)
	if err != nil {
		return err
	}
	if err := configuration.BindAndFreeze(binding); err != nil {
		return err
	}

	l.HTTP = session.NewHTTPListener(httpRoutes, l.Runtime)
	defer func() { l.CloseHTTP(time.Now().Add(session.OnStopBudget)) }()

	// 3. Authenticate and send the prepared configuration and declarations to Core.
	// Do not start serving instance requests unless Core accepts the registration.
	conn, err := session.Dial(l)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	ack, err := session.ClientHandshake(conn, l)
	if err != nil {
		return err
	}
	l.Runtime.Configure(l, ack, string(manifest.RoleAdapter))
	if err := prepare(conn, l, ack, encodedDescriptor, configuration); err != nil {
		return err
	}

	// 4. Publish the runtime before the read loop can dispatch callbacks.
	// Wait for Core to activate this Session, then serve instance calls until shutdown.
	rt := &runtime{fixture: fixture, adapter: a, descriptor: descriptor, protocolDescriptor: encodedDescriptor, config: configuration, instances: make(map[string]*entry)}
	sess, active, err := session.StartActivation(conn, session.StartOptions{
		Launch:  l,
		Ack:     ack,
		OnStop:  rt.OnStop,
		Handler: func(context.Context) wire.Handler { return rt.handle },
		BeforeStart: func(a *session.Activation, s *wire.Session) {
			rt.activation = a
			rt.session = s
		},
	})
	if err != nil {
		return err
	}
	return session.Serve(sess, active)
}

// reportDescriptorFailure sends a safe registration error to Core and retains the full cause locally.
// Connection or authentication failures are joined with the original declaration error.
func reportDescriptorFailure(l session.Launch, cause error) (err error) {
	l.Runtime = session.NewRuntime(l.InProcess)
	defer func() { err = errors.Join(err, l.Runtime.Close()) }()
	conn, err := session.Dial(l)
	if err != nil {
		return errors.Join(cause, err)
	}

	// The diagnostic must belong to an authenticated Session even though no runtime will start.
	ack, err := session.ClientHandshake(conn, l)
	if err != nil {
		return errors.Join(cause, err, conn.Close())
	}

	code := pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT
	var failure *validate.Error
	if errors.As(cause, &failure) {
		code = failure.Code
	}
	return session.SessionFailure(conn, ack.GetSessionId(), ack.GetChosenMinor(), l.PluginID,
		pb.SessionPhase_SESSION_PHASE_REGISTER, pb.FrameKind_FRAME_KIND_REGISTER, code, "invalid adapter descriptor", cause)
}

// prepare sends the frozen descriptor and prepared component config to Core and waits for PREPARED.
func prepare(conn *wire.Conn, l session.Launch, ack *pb.HelloAck, descriptor *pb.AdapterDescriptor, host ConfigHost) error {
	boot := ack.GetBootstrap()
	limits := boot.GetSessionLimits()

	// 1. Prepare component settings and profile overrides within the budget from Core.
	// If preparation fails, report a CONFIG error and do not register.
	if boot.GetPhaseLimits().GetConfigMs() == 0 || boot.GetPhaseLimits().GetOnStartMs() == 0 || boot.GetPreparationDeadlineUnixMs() == 0 || limits.GetMaxInflight() == 0 || limits.GetMaxPayloadBytes() == 0 || limits.GetRequestTimeoutMs() == 0 {
		return session.SessionFailure(conn, ack.SessionId, ack.ChosenMinor, l.PluginID, pb.SessionPhase_SESSION_PHASE_CONFIG, pb.FrameKind_FRAME_KIND_HELLO_ACK, pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "Bootstrap is missing valid phase or session limits", nil)
	}
	stop := session.WithWatchdog(conn, time.Until(time.UnixMilli(boot.GetPreparationDeadlineUnixMs())))
	defer stop()
	preparedConfig, schemaHash, err := host.Prepare(l, boot)
	if err != nil {
		failure := err.(*validate.Error)
		return session.SessionFailure(conn, ack.SessionId, ack.ChosenMinor, l.PluginID, pb.SessionPhase_SESSION_PHASE_CONFIG, pb.FrameKind_FRAME_KIND_UNSPECIFIED, failure.Code, failure.Message, err)
	}
	if err := host.SetProfileOverrides(l.Runtime.Ctx(), boot.GetProfileOverridesJson()); err != nil {
		return session.SessionFailure(conn, ack.SessionId, ack.ChosenMinor, l.PluginID, pb.SessionPhase_SESSION_PHASE_CONFIG, pb.FrameKind_FRAME_KIND_HELLO_ACK, pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "invalid profile overrides", err)
	}
	l.Runtime.Source = append(l.Runtime.Source, slog.String("adapter_id", descriptor.GetAdapterId()))

	// 2. Send the prepared settings and adapter declaration to Core in REGISTER.
	// Include HTTP routes only after their listener starts.
	reg := &pb.Register{
		CandidateConfigJson: string(preparedConfig.JSON),
		Migration:           &pb.MigrationState{Mode: pb.MigrationMode_MIGRATION_MODE_NONE},
		ConfigSchemaHash:    schemaHash,
		Adapter:             descriptor,
	}
	for _, correction := range preparedConfig.Corrections {
		reg.ConfigCorrections = append(reg.ConfigCorrections, &pb.ConfigCorrection{Path: correction.Path, Reason: string(correction.Reason), OriginalJson: string(correction.Old)})
	}
	if err := l.StartHTTP(boot); err != nil {
		return session.SessionFailure(conn, ack.SessionId, ack.ChosenMinor, l.PluginID, pb.SessionPhase_SESSION_PHASE_REGISTER, pb.FrameKind_FRAME_KIND_REGISTER, pb.ErrorCode_ERROR_CODE_INTERNAL, "prepare HTTP listener failed", err)
	}
	if l.HTTP != nil {
		session.AppendHTTPRoutes(reg, l.HTTP.Routes())
		l.ReportHTTP(reg)
	}
	frame, err := wire.ControlEnvelope(ack.SessionId, ack.ChosenMinor, l.PluginID, pb.FrameKind_FRAME_KIND_REGISTER, reg)
	if err != nil {
		return err
	}
	if err := conn.WriteFrame(frame); err != nil {
		if errors.Is(err, wire.ErrFrameTooLarge) {
			return session.SessionFailure(conn, ack.SessionId, ack.ChosenMinor, l.PluginID, pb.SessionPhase_SESSION_PHASE_REGISTER, pb.FrameKind_FRAME_KIND_REGISTER, pb.ErrorCode_ERROR_CODE_RESOURCE_EXHAUSTED, "registration exceeds 4 MiB", err)
		}
		return err
	}

	// 3. Accept only a matching PREPARED reply; Core can reject the registration before activation.
	frame, err = conn.ReadFrame()
	if err != nil {
		return err
	}
	if err := wire.CheckPeer(frame, ack.SessionId, ack.ChosenMinor, ""); err != nil {
		return err
	}
	result, err := validate.DecodeControl(frame)
	if err != nil {
		return err
	}
	switch result.(type) {
	case *pb.Prepared:
		return nil
	case *pb.SessionError:
		return &errcode.Error{Code: errcode.Code(validate.PublicCode(frame.GetError().GetCode())), Message: frame.GetError().GetSafeMessage()}
	default:
		return fmt.Errorf("unexpected %s during adapter preparation", frame.GetKind())
	}
}

// OnStop closes admission to new instances and aggregates errors from stopping existing ones.
func (r *runtime) OnStop(ctx context.Context) error {
	// 1. Block new starts and delivery for every account before waiting for any one account to stop.
	r.mu.Lock()
	r.stopping = true
	entries := make([]*entry, 0, len(r.instances))
	for _, e := range r.instances {
		if e.core != nil {
			e.core.stopped.Store(true)
		}
		entries = append(entries, e)
	}
	r.mu.Unlock()

	// 2. Stop the accounts outside the shared lock. Keep going if one fails so the others still get stopped.
	var errs []error
	for _, e := range entries {
		if err := r.stopEntry(ctx, e); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// stopEntry closes delivery and stops the platform under the instance lifecycle lock.
// It clears busy after Stop returns. On success it also clears instance and config. core and capabilities are preserved.
func (r *runtime) stopEntry(ctx context.Context, e *entry) error {
	// 1. Close delivery for this account and hold its lifecycle lock so Start cannot replace it mid-stop.
	e.lifecycle.Lock()
	defer e.lifecycle.Unlock()
	r.mu.Lock()
	instance := e.instance
	if instance == nil {
		r.mu.Unlock()
		return nil
	}
	e.busy = true
	e.core.stopped.Store(true)
	core := e.core
	cfg := e.config
	r.mu.Unlock()

	// 2. Let any menu callback finish before calling the platform's Stop.
	// Otherwise the callback could still update the account while it shuts down.
	core.commandSync.Lock()
	defer core.commandSync.Unlock()
	err := instance.Stop(ctx)

	// 3. Clear the account and its config only on success. If Stop fails, keep them for another stop attempt;
	// delivery remains closed.
	r.mu.Lock()
	e.busy = false
	if err == nil {
		e.instance = nil
		e.config = nil
	}
	r.mu.Unlock()
	if err != nil {
		return errors.New(session.ConfigSafeError(err, cfg))
	}
	return nil
}

// operationEntry finds the running instance for id and generation. If id was
// reused after a restart, a request with the old generation is rejected. A
// nonempty rpc must be supported by the instance. Hold r.mu from this check
// until the caller has copied the instance it needs.
func (r *runtime) operationEntry(id string, generation uint64, rpc string) (*entry, *pb.ErrorInfo) {
	e := r.instances[id]
	if e == nil {
		return nil, &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_NOT_FOUND, SafeMessage: "adapter instance not found"}
	}
	if e.core != nil && e.core.generation != generation {
		return nil, &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_UNAVAILABLE, SafeMessage: "adapter instance generation changed"}
	}
	if e.busy || e.instance == nil || e.core.stopped.Load() {
		return nil, &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_UNAVAILABLE, SafeMessage: "adapter instance is not running"}
	}
	if !r.supportsOperation(e.instance, e.capabilities, rpc) {
		return nil, &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_UNSUPPORTED, SafeMessage: "adapter operation is not declared in the frozen registry"}
	}
	return e, nil
}

// serviceHandlers maps the fixed instance RPC names to their runtime handlers.
var serviceHandlers = map[string]func(*runtime, context.Context, *wire.Inbound) wire.Response{
	wire.ServiceAdapterCheckMessage:  (*runtime).checkMessage,
	wire.ServiceAdapterOperations:    (*runtime).operations,
	wire.ServiceAdapterCommandMenu:   (*runtime).commandMenu,
	wire.ServiceAdapterInstanceStart: (*runtime).startInstance,
	wire.ServiceAdapterInstanceStop:  (*runtime).stopInstance,
	wire.ServiceAdapterMediaRead:     (*runtime).readPlatformMedia,
	wire.ServiceAdapterCommandsSync:  (*runtime).syncCommands,
	wire.ServiceAdapterReadNodes:     (*runtime).readNodes,
	wire.ServiceAdapterAction:        (*runtime).invokeAction,
	wire.ServiceAdapterEdit:          (*runtime).editMessage,
	wire.ServiceAdapterDelete:        (*runtime).deleteMessages,
	wire.ServiceAdapterSend:          (*runtime).sendMessage,
}

// handle dispatches configuration calls and the fixed adapter instance RPCs.
func (r *runtime) handle(ctx context.Context, in *wire.Inbound) wire.Response {
	switch in.Target {
	case wire.ServiceConfigPrepare, wire.ServiceConfigApply, wire.ServiceConfigDiscard, wire.ServiceConfigStatus:
		return r.config.HandleConfig(ctx, in)
	case wire.ServiceProfileSetOverrides:
		return r.config.HandleProfileOverrides(ctx, in)
	}

	handler, ok := serviceHandlers[in.Target]
	if !ok {
		return session.DispatchError(pb.ErrorCode_ERROR_CODE_NOT_FOUND, "adapter service not found")
	}

	return handler(r, ctx, in)
}

// startInstance starts the account requested by Core.
// If its settings are invalid, leave the running instance alone.
// If the platform fails to start, disable delivery and discard the settings
// for this attempt. On success, return the account ID and its capabilities.
func (r *runtime) startInstance(ctx context.Context, in *wire.Inbound) wire.Response {
	// 1. Require a valid generation and settings already prepared by Core.
	// On failure, return before changing runtime state.
	request := &pb.AdapterInstanceStartRequest{}
	if err := registry.Decode(in.Payload, request); err != nil {
		return session.DispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, err.Error())
	}
	if request.InstanceGeneration == 0 {
		return session.DispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "adapter instance generation is required")
	}

	// Core has already applied the account defaults and checked the fields.
	// Reject the request if we would have to change those settings here.
	// Do not run the plugin loader for an account.
	raw := []byte(request.ConfigJson)
	accountConfig, err := registry.PrepareConfig(ctx, nil, r.config.AdapterConfigSchema(), raw, true)
	if err != nil {
		failure := err.(*validate.Error)
		if failure.Code == pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION {
			return session.DispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "adapter instance configuration is not prepared")
		}
		return session.DispatchError(failure.Code, failure.Message)
	}

	// 2. Take the account's lifecycle lock, then reject shutdown or a
	// duplicate start. Release r.mu while waiting for that lock because the
	// current Start or Stop needs r.mu to finish.
	r.mu.Lock()
	if r.stopping {
		r.mu.Unlock()
		return session.DispatchError(pb.ErrorCode_ERROR_CODE_UNAVAILABLE, "adapter runtime is stopping")
	}
	e := r.instances[request.InstanceId]
	if e == nil {
		e = &entry{}
		r.instances[request.InstanceId] = e
	}
	r.mu.Unlock()

	// Another call could start the account or shut down the runtime
	// while we wait. Check both again after taking the instance lock.
	e.lifecycle.Lock()
	defer e.lifecycle.Unlock()
	r.mu.Lock()
	if r.stopping {
		r.mu.Unlock()
		return session.DispatchError(pb.ErrorCode_ERROR_CODE_UNAVAILABLE, "adapter runtime is stopping")
	}
	if e.instance != nil {
		r.mu.Unlock()
		return session.DispatchError(pb.ErrorCode_ERROR_CODE_ALREADY_EXISTS, "adapter instance already started")
	}

	// 3. Call the platform outside r.mu so Start can use the Core client.
	// If Start fails, disable this client's delivery and clear the account
	// settings. Do not register a running instance.
	core := &coreClient{runtime: r, instanceID: request.InstanceId, generation: request.InstanceGeneration}
	e.busy = true
	e.core = core
	e.config = []byte(request.ConfigJson) // Keep our own copy for error redaction.
	r.mu.Unlock()

	start := adapter.StartRequest{
		InstanceID: request.InstanceId, ConfigJSON: raw, Cursor: request.Cursor,
		Config: config.Config(accountConfig.Config), DataDir: registry.DataDir(ctx),
	}
	instance, err := r.adapter.Start(ctx, start, core)
	r.mu.Lock()
	e.busy = false
	if err != nil {
		core.stopped.Store(true)
		e.config = nil
		r.mu.Unlock()
		code := pb.ErrorCode_ERROR_CODE_INTERNAL
		message := session.ConfigSafeError(err, []byte(request.ConfigJson))
		var public *errcode.Error
		if errors.As(err, &public) {
			code = pb.ErrorCode(public.Code)
			// The response carries the code separately.
			message = strings.TrimPrefix(message, public.Code.String()+": ")
		}
		return session.DispatchError(code, message)
	}

	// 4. Only after Start succeeds, publish the running instance and its capabilities together.
	// Return the account details to Core.
	e.instance = instance
	e.capabilities = r.instanceCapabilities(request.InstanceId, instance)
	capabilities := e.capabilities
	r.mu.Unlock()
	account := instance.Account()
	core.connection.Lock()
	core.account.Store(&account.ID)
	response := &pb.AdapterInstanceStartResponse{AccountId: account.ID, Capabilities: capabilities, ConnectionError: core.reconnect}
	core.connection.Unlock()
	if controller, ok := instance.(adapter.CommandMenuController); ok && r.supportsOperation(instance, capabilities, adapterops.MenuRPC) {
		menuConfig := controller.CommandMenuConfig()
		response.CommandMenu = &pb.CommandMenuConfig{AutoSyncCommands: menuConfig.AutoSyncCommands, ClearCommandsOnDisable: menuConfig.ClearCommandsOnDisable}
	}
	if account.DisplayName != "" {
		response.AccountDisplayName = &account.DisplayName
	}
	if account.Username != "" {
		response.AccountUsername = &account.Username
	}
	return session.ProtoResponse(response, nil)
}

// stopInstance stops the specified instance and retains its state if platform Stop fails.
func (r *runtime) stopInstance(ctx context.Context, in *wire.Inbound) wire.Response {
	request := &pb.AdapterInstanceStopRequest{}
	if err := registry.Decode(in.Payload, request); err != nil {
		return session.DispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, err.Error())
	}
	r.mu.Lock()
	e, ok := r.instances[request.InstanceId]
	r.mu.Unlock()
	if !ok {
		return session.DispatchError(pb.ErrorCode_ERROR_CODE_NOT_FOUND, "adapter instance not found")
	}
	if err := r.stopEntry(ctx, e); err != nil {
		return session.DispatchError(pb.ErrorCode_ERROR_CODE_INTERNAL, err.Error())
	}
	return session.ProtoResponse(&pb.AdapterInstanceStopResponse{}, nil)
}

// readPlatformMedia returns a platform file chunk, its next offset and any safe platform error.
func (r *runtime) readPlatformMedia(ctx context.Context, in *wire.Inbound) wire.Response {
	// 1. Reject reads outside the chunk limit or meant for an old instance. Keep the matched reader and its redaction settings.
	request := &pb.AdapterMediaReadRequest{}
	if err := registry.Decode(in.Payload, request); err != nil {
		return session.DispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, err.Error())
	}
	if request.Length == 0 || request.Length > wire.MaxMediaChunk {
		return session.DispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "invalid media read length")
	}
	r.mu.Lock()
	e, safe := r.operationEntry(request.InstanceId, request.InstanceGeneration, adapterops.MediaReadRPC)
	if safe != nil {
		r.mu.Unlock()
		return wire.Response{Err: safe}
	}
	source, supported := e.instance.(adapter.PlatformFileReader)
	cfg := e.config
	r.mu.Unlock()
	if !supported {
		return session.DispatchError(pb.ErrorCode_ERROR_CODE_UNSUPPORTED, "adapter instance does not support media reads")
	}

	// 2. Read without holding the state lock. Return partial bytes and the next offset even if the platform reports an error.
	data, next, eof, err := source.ReadPlatformFile(ctx, request.FileId, request.Offset, request.Length)
	if err != nil {
		code := pb.ErrorCode_ERROR_CODE_UNAVAILABLE
		message := err.Error()
		var public *errcode.Error
		if errors.As(err, &public) {
			code = validate.PublicCode(pb.ErrorCode(public.Code))
			message = public.Message
		}
		return session.ProtoResponse(&pb.AdapterMediaReadResponse{Data: data, NextOffset: next, Eof: eof}, &pb.ErrorInfo{Code: code, SafeMessage: session.ConfigSafeError(errors.New(message), cfg)})
	}
	return session.ProtoResponse(&pb.AdapterMediaReadResponse{Data: data, NextOffset: next, Eof: eof}, nil)
}

// syncCommands serializes command synchronization with other menu operations on the instance.
func (r *runtime) syncCommands(ctx context.Context, in *wire.Inbound) wire.Response {
	// 1. Select the current instance and its shared menu lock after checking synchronization eligibility.
	request := &pb.AdapterCommandsSyncRequest{}
	if err := registry.Decode(in.Payload, request); err != nil {
		return session.DispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, err.Error())
	}
	r.mu.Lock()
	e, rejected := r.operationEntry(request.InstanceId, request.InstanceGeneration, adapterops.SyncRPC)
	if rejected != nil {
		r.mu.Unlock()
		return wire.Response{Err: rejected}
	}
	core := e.core
	r.mu.Unlock()

	// 2. After the previous callback returns, recheck cancellation and that the instance is still current.
	core.commandSync.Lock()
	defer core.commandSync.Unlock()
	if err := ctx.Err(); err != nil {
		code := pb.ErrorCode_ERROR_CODE_CANCELLED
		if errors.Is(err, context.DeadlineExceeded) {
			code = pb.ErrorCode_ERROR_CODE_DEADLINE_EXCEEDED
		}
		return session.DispatchError(code, err.Error())
	}
	r.mu.Lock()
	if e.core != core || e.busy || e.instance == nil || core.stopped.Load() {
		r.mu.Unlock()
		return session.DispatchError(pb.ErrorCode_ERROR_CODE_UNAVAILABLE, "adapter instance is not running")
	}
	synchronizer, supported := e.instance.(adapter.CommandSynchronizer)
	r.mu.Unlock()
	if !supported {
		return session.DispatchError(pb.ErrorCode_ERROR_CODE_UNSUPPORTED, "adapter instance does not support command synchronization")
	}

	// 3. Keep the menu lock while running platform code outside the shared state lock.
	safe := synchronizer.SyncCommands(ctx, convert.CommandMenuFromProto(request.Commands))
	return session.ProtoResponse(&pb.AdapterCommandsSyncResponse{}, convert.ErrorToProto(safe))
}

// readNodes validates a forwarded message's account and returns its nodes with any platform error.
func (r *runtime) readNodes(ctx context.Context, in *wire.Inbound) wire.Response {
	// 1. Authorize the read against one running instance. The request generation, chat and reference must match it.
	request := &pb.AdapterReadNodesRequest{}
	if err := registry.Decode(in.Payload, request); err != nil {
		return session.DispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, err.Error())
	}
	r.mu.Lock()
	e, rejected := r.operationEntry(request.InstanceId, request.InstanceGeneration, adapterops.NodesRPC)
	if rejected != nil {
		r.mu.Unlock()
		return wire.Response{Err: rejected}
	}
	instance := e.instance
	reader, supported := instance.(adapter.NodesReader)
	r.mu.Unlock()
	if !supported {
		return session.DispatchError(pb.ErrorCode_ERROR_CODE_UNSUPPORTED, "adapter instance does not support node reads")
	}

	// Check ownership on the captured account, not whatever is currently registered under its name.
	target := request.Target
	if target.GetAdapterInstanceId() != request.InstanceId || target.GetAccountId() != instance.Account().ID || target.GetAdapterId() != r.descriptor.AdapterID || target.GetChatId() == "" {
		return session.DispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "node target does not match instance")
	}
	if err := validate.ReadNodes(request.Segment); err != nil {
		return session.DispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, err.Error())
	}

	// 2. Fetch nodes through that account and return any recovered nodes with the platform error.
	decoded := convert.ChainFromProto(&pb.MessageChain{Segments: []*pb.Segment{{Data: &pb.Segment_Forward{Forward: request.Segment}}}}, target)[0].(message.ForwardSegment)
	nodes, safe := reader.ReadNodes(ctx, convert.SessionFromProto(target), decoded)
	chain, err := convert.ChainToProto(message.Chain{message.ForwardSegment{Items: nodes}}, target)
	if err != nil {
		return session.DispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, err.Error())
	}
	return session.ProtoResponse(&pb.ReadNodesResponse{Items: chain.Segments[0].GetForward().Items}, convert.ErrorToProto(safe))
}

// invokeAction executes a platform action on the selected instance and returns any JSON result with the safe error.
func (r *runtime) invokeAction(ctx context.Context, in *wire.Inbound) wire.Response {
	request := &pb.AdapterActionRequest{}
	if err := registry.Decode(in.Payload, request); err != nil {
		return session.DispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, err.Error())
	}
	r.mu.Lock()
	e, rejected := r.operationEntry(request.InstanceId, request.InstanceGeneration, "")
	if rejected != nil {
		r.mu.Unlock()
		return wire.Response{Err: rejected}
	}
	instance := e.instance
	r.mu.Unlock()
	result, safe := r.adapter.Action(instance, ctx, convert.SessionFromProto(request.Target), request.Name, request.Version, json.RawMessage(request.ParamsJson))
	if len(result) == 0 && safe != nil {
		return wire.Response{Err: convert.ErrorToProto(safe)}
	}
	return session.ProtoResponse(&pb.ActionResponse{ResultJson: string(result)}, convert.ErrorToProto(safe))
}

// editMessage edits on the current instance generation and returns the receipt with any platform error.
func (r *runtime) editMessage(ctx context.Context, in *wire.Inbound) wire.Response {
	request := &pb.AdapterEditRequest{}
	if err := registry.Decode(in.Payload, request); err != nil {
		return session.DispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, err.Error())
	}
	r.mu.Lock()
	e, rejected := r.operationEntry(request.InstanceId, request.InstanceGeneration, adapterops.EditRPC)
	if rejected != nil {
		r.mu.Unlock()
		return wire.Response{Err: rejected}
	}
	editor, supported := e.instance.(adapter.Editor)
	r.mu.Unlock()
	if !supported {
		return session.DispatchError(pb.ErrorCode_ERROR_CODE_UNSUPPORTED, "adapter instance does not support message editing")
	}

	result, safe := editor.Edit(ctx, convert.SessionFromProto(request.Target), request.PlatformMessageId, convert.ChainFromProto(request.Chain, request.Target))
	if result == nil {
		return wire.Response{Err: convert.ErrorToProto(safe)}
	}

	encoded, err := convert.SendResultToProto(result, request.Target)
	if err != nil {
		return session.DispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, err.Error())
	}
	return session.ProtoResponse(encoded, convert.ErrorToProto(safe))
}

// deleteMessages verifies the account and retracts messages on the current instance generation.
func (r *runtime) deleteMessages(ctx context.Context, in *wire.Inbound) wire.Response {
	request := &pb.AdapterDeleteRequest{}
	if err := registry.Decode(in.Payload, request); err != nil {
		return session.DispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, err.Error())
	}
	r.mu.Lock()
	e, rejected := r.operationEntry(request.InstanceId, request.InstanceGeneration, adapterops.DeleteRPC)
	if rejected != nil {
		r.mu.Unlock()
		return wire.Response{Err: rejected}
	}
	instance := e.instance
	r.mu.Unlock()

	// Check the account on the instance the request is about to use, not on a replacement.
	if instance.Account().ID != request.Target.GetAccountId() {
		return session.DispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "target adapter or account does not match instance")
	}
	deleter, supported := instance.(adapter.Deleter)
	if !supported {
		return session.DispatchError(pb.ErrorCode_ERROR_CODE_UNSUPPORTED, "adapter instance does not support message deletion")
	}

	result, safe := deleter.Delete(ctx, convert.SessionFromProto(request.Target), request.PlatformMessageIds)
	if result == nil {
		return wire.Response{Err: convert.ErrorToProto(safe)}
	}
	return session.ProtoResponse(convert.DeleteResultToProto(result, request.Target), convert.ErrorToProto(safe))
}

// sendMessage uses the frozen adapter registry to send and returns the receipt with any platform error.
func (r *runtime) sendMessage(ctx context.Context, in *wire.Inbound) wire.Response {
	request := &pb.AdapterSendRequest{}
	if err := registry.Decode(in.Payload, request); err != nil {
		return session.DispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, err.Error())
	}
	r.mu.Lock()
	e, rejected := r.operationEntry(request.InstanceId, request.InstanceGeneration, "")
	if rejected != nil {
		r.mu.Unlock()
		return wire.Response{Err: rejected}
	}
	instance := e.instance
	r.mu.Unlock()

	result, safe := registry.SendAdapterMessage(r.adapter, instance, ctx, request.Target, request.Chain)
	if result == nil {
		return wire.Response{Err: convert.ErrorToProto(safe)}
	}

	// Keep the receipt on error so the caller can tell which parts went through.
	encoded, err := convert.SendResultToProto(result, request.Target)
	if err != nil {
		return session.DispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, err.Error())
	}
	return session.ProtoResponse(encoded, convert.ErrorToProto(safe))
}

// instanceCapabilities copies the frozen production capabilities or derives fixture capabilities.
func (r *runtime) instanceCapabilities(id string, instance adapter.Instance) []*pb.Capability {
	if r.fixture == nil {
		declared := r.protocolDescriptor.GetCapabilities()
		capabilities := make([]*pb.Capability, len(declared))
		for index, capability := range declared {
			capabilities[index] = proto.CloneOf(capability)
		}
		return capabilities
	}

	// Fixtures specify account capabilities explicitly. Media reads still require the instance interface.
	configured := r.fixture.Capabilities[id]
	capabilities := make([]*pb.Capability, 0, len(configured)+1)
	for _, item := range configured {
		if item.Name == adapterops.MediaCapability {
			continue
		}
		capability := &pb.Capability{Name: item.Name, Version: item.Version, Supported: item.Supported}
		if item.TextLimit != 0 {
			capability.TextLimit = &pb.TextLimit{Max: item.TextLimit, Unit: pb.TextUnit(item.TextUnit)}
		}
		capabilities = append(capabilities, capability)
	}
	if _, ok := instance.(adapter.PlatformFileReader); ok {
		capabilities = append(capabilities, &pb.Capability{Name: adapterops.MediaCapability, Version: adapterops.Version, Supported: true})
	}
	return capabilities
}

// call sends a Core service request on an active adapter Session and decodes a successful result.
func (c *coreClient) call(ctx context.Context, target string, request, response proto.Message) error {
	a := c.runtime.activation
	if !a.Ready() || a.Stopping() {
		return &errcode.Error{Code: errcode.FailedPrecondition, Message: "adapter session is not active"}
	}

	payload, err := registry.EncodeProtoPayload(request)
	if err != nil {
		return err
	}
	result, err := c.runtime.session.Call(ctx, wire.Request{Target: target, Payload: payload})

	if result.Err != nil {
		return &errcode.Error{Code: errcode.Code(validate.PublicCode(result.Err.GetCode())), Message: result.Err.GetSafeMessage()}
	}
	if err != nil {
		return err
	}
	return registry.Decode(result.Payload, response)
}

// Emit submits a single event through the batch path. A false result and
// nil error mean the event was not enqueued, not that the update failed.
func (c *coreClient) Emit(ctx context.Context, ev *message.Event, options ...adapter.EmitOption) (bool, error) {
	admissions, err := c.EmitBatch(ctx, []*message.Event{ev}, options...)
	if err != nil {
		return false, err
	}
	return admissions[0], nil
}

// EmitBatch submits the nonempty event list for one platform update.
func (c *coreClient) EmitBatch(ctx context.Context, events []*message.Event, options ...adapter.EmitOption) ([]bool, error) {
	// 1. Pin the verified account once for the entire platform update.
	if c.stopped.Load() {
		return nil, errcode.FailedPrecondition.New("adapter instance has stopped")
	}
	account := c.account.Load()
	if account == nil {
		return nil, errcode.FailedPrecondition.New("adapter account is still starting")
	}
	if len(events) == 0 {
		return nil, errcode.InvalidArgument.New("an adapter update requires at least one event")
	}

	// 2. Bind and encode every event before sending one RPC. A local error
	// reports the input index without publishing an earlier valid prefix.
	request := &pb.AdapterDeliverRequest{
		InstanceId:         c.instanceID,
		InstanceGeneration: c.generation,
		Events:             make([]*pb.Event, len(events)),
		UpdateCursor:       adapteremit.Cursor(options),
	}
	for index, event := range events {
		bound, err := adapteremit.Bind(event, c.runtime.protocolDescriptor.AdapterId, c.instanceID, *account)
		if err != nil {
			return nil, adapteremit.EventError(index, err)
		}
		encoded, err := convert.EventToProto(&bound)
		if err != nil {
			return nil, adapteremit.EventError(index, err)
		}
		request.Events[index] = encoded
	}

	// 3. Send the complete batch once. Use only Core's admission flags in input order.
	// A missing flag is a protocol error, not permission to replay the whole batch.
	response := &pb.AdapterDeliverResponse{}
	if err := c.call(ctx, wire.ServiceCoreAdapterDeliver, request, response); err != nil {
		return nil, err
	}
	if len(response.Admissions) != len(events) {
		return nil, errcode.Internal.New("adapter update reply has an invalid admission count")
	}
	return response.Admissions, nil
}

// SaveCursor stores the current instance's receive position without
// emitting an event. A nil or empty cursor explicitly clears the position;
// it is not the same as omitting the cursor option from EmitBatch.
func (c *coreClient) SaveCursor(ctx context.Context, cursor []byte) error {
	if c.stopped.Load() {
		return &errcode.Error{Code: errcode.FailedPrecondition, Message: "adapter instance has stopped"}
	}
	return c.call(ctx, wire.ServiceCoreAdapterCursor, &pb.AdapterCursorRequest{InstanceId: c.instanceID, InstanceGeneration: c.generation, Cursor: cursor}, &pb.AdapterCursorResponse{})
}

// ReadMedia reads a chunk and returns its bytes, next offset and end-of-file flag.
func (c *coreClient) ReadMedia(ctx context.Context, token string, offset uint64, length uint32) ([]byte, uint64, bool, error) {
	if c.stopped.Load() {
		return nil, 0, false, &errcode.Error{Code: errcode.FailedPrecondition, Message: "adapter instance has stopped"}
	}
	response := &pb.ReadResponse{}
	if err := c.call(ctx, wire.ServiceMediaRead, &pb.ReadRequest{Token: token, Offset: offset, Length: length}, response); err != nil {
		return nil, 0, false, err
	}
	return response.Data, response.NextOffset, response.Eof, nil
}

// ReportFailure reports a safe error to Core and closes delivery even if the report fails.
func (c *coreClient) ReportFailure(ctx context.Context, safe *errcode.Error) error {
	c.stopped.Store(true)
	return c.call(ctx, wire.ServiceCoreAdapterStatus, &pb.AdapterStatusRequest{InstanceId: c.instanceID, InstanceGeneration: c.generation, State: pb.AdapterInstanceState_ADAPTER_INSTANCE_STATE_FAILED, SafeError: convert.ErrorToProto(safe)}, &pb.AdapterStatusResponse{})
}

// ReportConnection reports a lost or restored platform connection to Core.
// Before the account is verified, it keeps the error for the start response.
func (c *coreClient) ReportConnection(ctx context.Context, safe *errcode.Error) error {
	if c.stopped.Load() {
		return &errcode.Error{Code: errcode.FailedPrecondition, Message: "adapter instance has stopped"}
	}
	c.connection.Lock()
	defer c.connection.Unlock()
	reported := convert.ErrorToProto(safe)
	if c.account.Load() == nil {
		c.reconnect = reported
		return nil
	}
	if reported == nil && c.reconnect == nil {
		return nil
	}

	request := &pb.AdapterStatusRequest{InstanceId: c.instanceID, InstanceGeneration: c.generation, State: pb.AdapterInstanceState_ADAPTER_INSTANCE_STATE_RUNNING}
	if reported != nil {
		request.State, request.SafeError = pb.AdapterInstanceState_ADAPTER_INSTANCE_STATE_RECONNECTING, reported
		// Remember the error even if this call fails, so the next nil clears whatever Core stored.
		c.reconnect = reported
	}
	if err := c.call(ctx, wire.ServiceCoreAdapterStatus, request, &pb.AdapterStatusResponse{}); err != nil {
		return err
	}
	c.reconnect = reported
	return nil
}

// MediaURL returns an accessible media URL and its expiration time.
func (c *coreClient) MediaURL(ctx context.Context, token, baseURL string) (string, time.Time, error) {
	if c.stopped.Load() {
		return "", time.Time{}, &errcode.Error{Code: errcode.FailedPrecondition, Message: "adapter instance has stopped"}
	}
	response := &pb.MediaURLResponse{}
	if err := c.call(ctx, wire.ServiceMediaURL, &pb.MediaURLRequest{Token: token, BaseUrl: baseURL}, response); err != nil {
		return "", time.Time{}, err
	}
	return response.Url, time.UnixMilli(response.ExpiresAtUnixMs), nil
}
