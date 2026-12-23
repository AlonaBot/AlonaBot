package sdk

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/AlonaBot/AlonaBot/contracts/adapterops"
	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/componentresources"
	"github.com/AlonaBot/AlonaBot/internal/inproc"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"github.com/AlonaBot/AlonaBot/sdk/config"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/history"
	"github.com/AlonaBot/AlonaBot/sdk/internal/adapteremit"
	adapter "github.com/AlonaBot/AlonaBot/sdk/internal/adapterhost"
	"github.com/AlonaBot/AlonaBot/sdk/internal/adapterhttp"
	"github.com/AlonaBot/AlonaBot/sdk/internal/convert"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
	"github.com/AlonaBot/AlonaBot/sdk/message"
	"google.golang.org/protobuf/proto"
)

// adapterBinding lets the runtime serve a typed adapter without importing
// the public builder. Its declarations and dispatch tables must come from
// one registry snapshot for the lifetime of a Session.
type adapterBinding interface {
	registry.AdapterDispatchSource[adapter.Instance]
	Owner() any
	Start(context.Context, adapter.StartRequest, adapter.Core) (adapter.Instance, error)
	Action(adapter.Instance, context.Context, string, string, uint32, json.RawMessage) (json.RawMessage, *errcode.Error)
}

// adapterRuntime ensures Start and Stop do not run together for one instance.
// It releases the shared state lock before calling the platform. The Session
// must activate before an account can send requests to Core. Stopping one
// instance blocks its delivery without stopping the other accounts.
type adapterRuntime struct {
	fixture    *inproc.AdapterFixture
	activation *activation // published before Session.Start; gates outgoing calls
	adapter    adapterBinding
	descriptor *convert.Descriptor
	// protocolDescriptor is the protobuf declaration sent to Core at registration.
	// Instance capability queries read the same declaration rather than the mutable builder.
	protocolDescriptor *pb.AdapterDescriptor
	config             *Plugin
	mu                 sync.Mutex // guards instance registration, state and config
	stopping           bool       // set with the stop snapshot to prevent pending starts
	instances          map[string]*adapterEntry
	session            *wire.Session // set before Session.Start and immutable afterward
}

// adapterConfig lets an adapter use plugin configuration and hot-update callbacks.
//
// Register OnConfigLoad and OnConfigChanged while building the adapter.
// The SDK reads plugin_config_schema.json from this adapter's resources
// and prepares the Plugin configuration before calling Adapter.Start.
//
// That configuration belongs to the component as a whole. For the settings
// of the account being started, read Config from its adapter.Context.
type adapterConfig interface {
	// PluginConfig returns a non-nil Plugin with its configuration callbacks
	// registered. The SDK prepares it before Start reads its values.
	PluginConfig() *Plugin
}

// adapterEntry holds a single instance's state and config for redacting platform errors.
// adapterRuntime.mu guards busy, config, instance, capabilities and core.
type adapterEntry struct {
	lifecycle    sync.Mutex // serializes Start and Stop for this instance
	busy         bool       // true while starting or stopping
	config       []byte     // copy kept for redaction; clear on failed start or successful stop
	instance     adapter.Instance
	capabilities []*pb.Capability // immutable after publication; fixtures can supply explicit capabilities
	core         *adapterCore
}

type adapterCore struct {
	runtime     *adapterRuntime
	instanceID  string
	generation  uint64                 // Startup generation carried by requests for this particular instance.
	account     atomic.Pointer[string] // verified before the instance start response
	stopped     atomic.Bool            // latched when stopping or reporting failure so no new delivery can start
	commandSync sync.Mutex             // held until the menu callback actually returns, even after RPC expiry
	connection  sync.Mutex             // orders connection reports with the start response
	reconnect   *pb.ErrorInfo          // last connection error Core knows or will learn at startup; guarded by connection
}

// runAdapterProcess reads the standalone launch environment and starts an adapter with its bound resources.
func runAdapterProcess(a adapterBinding, binding componentresources.Binding) error {
	setupLogging()
	l, err := readLaunch()
	if err != nil {
		return err
	}
	return runAdapterSession(a, l, binding, nil)
}

// runAdapterSession freezes the adapter declarations and serves instance requests until the Session stops.
// Invalid declarations are reported over an authenticated connection before runtime preparation.
func runAdapterSession(a adapterBinding, l launch, binding componentresources.Binding, fixture *inproc.AdapterFixture) (err error) {
	// 1. Validate and encode the Session's declarations without starting any services.
	// On failure, authenticate only to report the error to Core.
	if fixture != nil && fixture.Declarations != nil {
		registry.SetAdapterFixtureDeclarations(a, fixture.Declarations)
	}
	descriptor, err := registry.FreezeAdapter(a)
	if err := errors.Join(err, binding.Resources.Err); err != nil {
		return reportAdapterDescriptorFailure(l, err)
	}

	encodedDescriptor, err := convert.DescriptorToProto(descriptor)
	if err != nil {
		return reportAdapterDescriptorFailure(l, err)
	}

	// 2. Reserve the runtime and bind the adapter's own configuration and HTTP routes.
	// Release the resources opened here if later preparation fails.
	lock, err := acquireRuntimeLock(l.runtimeLockPath)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, lock.Unlock()) }()
	l.runtime = newComponentSession(l.inProcess)
	defer func() { err = errors.Join(err, l.runtime.close()) }()

	// Reuse the configuration registered by the adapter so Start reads the same values.
	owner := a.Owner()
	var configuration *Plugin
	if configurable, ok := owner.(adapterConfig); ok {
		configuration = configurable.PluginConfig()
	} else {
		configuration = NewPlugin()
	}
	configuration.bindResources(binding)

	httpRoutes, err := adapterhttp.Collect(owner)
	if err != nil {
		return err
	}
	if err := errors.Join(configuration.errs...); err != nil {
		return err
	}
	configuration.freeze()

	l.http = newHTTPListener(httpRoutes, l.runtime)
	defer func() { l.closeHTTP(time.Now().Add(onStopBudget)) }()

	// 3. Authenticate and send the prepared configuration and declarations to Core.
	// Do not start serving instance requests unless Core accepts the registration.
	conn, err := dial(l)
	if err != nil {
		return err
	}
	defer conn.Close()
	ack, err := clientHandshake(conn, l)
	if err != nil {
		return err
	}
	l.runtime.configure(l, ack, string(manifest.RoleAdapter))
	if err := prepareAdapter(conn, l, ack, encodedDescriptor, configuration); err != nil {
		return err
	}

	// 4. Publish the runtime before the read loop can dispatch callbacks.
	// Wait for Core to activate this Session, then serve instance calls until shutdown.
	runtime := &adapterRuntime{fixture: fixture, adapter: a, descriptor: descriptor, protocolDescriptor: encodedDescriptor, config: configuration, instances: make(map[string]*adapterEntry)}
	active := &activation{l: l, ack: ack, onStop: runtime.OnStop, readyCh: make(chan struct{}), failErr: make(chan error, 1), finished: make(chan struct{})}
	active.lifetime, active.stopLifetime = context.WithCancel(l.runtime.ctx)
	limits := ack.GetBootstrap().GetSessionLimits()
	active.sess = wire.New(conn, wire.Options{Local: pb.InitiatorSide_INITIATOR_SIDE_PLUGIN, SessionID: ack.GetSessionId(), ProtocolMinor: ack.GetChosenMinor(), SourcePluginID: l.pluginID,
		Handler: l.runtime.handler(runtime.handle, nil), Admit: active.admit, Control: active.control, MaxInflight: int(limits.GetMaxInflight()), MaxBytes: int64(limits.GetMaxPayloadBytes()), DefaultDeadline: time.Duration(limits.GetRequestTimeoutMs()) * time.Millisecond})
	runtime.activation = active
	runtime.session = active.sess
	if l.http != nil {
		l.http.activate(active)
	}
	active.publish()
	active.sess.Start() // publish the Session before the read loop can invoke callbacks
	if err := active.waitReady(); err != nil {
		return err
	}
	return serve(active.sess, active)
}

// reportAdapterDescriptorFailure sends a safe registration error to Core and retains the full cause locally.
// Connection or authentication failures are joined with the original declaration error.
func reportAdapterDescriptorFailure(l launch, cause error) (err error) {
	l.runtime = newComponentSession(l.inProcess)
	defer func() { err = errors.Join(err, l.runtime.close()) }()
	conn, err := dial(l)
	if err != nil {
		return errors.Join(cause, err)
	}

	// The diagnostic must belong to an authenticated Session even though no runtime will start.
	ack, err := clientHandshake(conn, l)
	if err != nil {
		return errors.Join(cause, err, conn.Close())
	}

	code := pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT
	var failure *validate.Error
	if errors.As(cause, &failure) {
		code = failure.Code
	}
	return sessionFailure(conn, ack.GetSessionId(), ack.GetChosenMinor(), l.pluginID,
		pb.SessionPhase_SESSION_PHASE_REGISTER, pb.FrameKind_FRAME_KIND_REGISTER, code, "invalid adapter descriptor", cause)
}

// prepareAdapter sends the frozen descriptor and prepared component config to Core and waits for PREPARED.
func prepareAdapter(conn *wire.Conn, l launch, ack *pb.HelloAck, descriptor *pb.AdapterDescriptor, root *Plugin) error {
	boot := ack.GetBootstrap()
	limits := boot.GetSessionLimits()

	// 1. Prepare component settings and profile overrides within the budget from Core.
	// If preparation fails, report a CONFIG error and do not register.
	if boot.GetPhaseLimits().GetConfigMs() == 0 || boot.GetPhaseLimits().GetOnStartMs() == 0 || boot.GetPreparationDeadlineUnixMs() == 0 || limits.GetMaxInflight() == 0 || limits.GetMaxPayloadBytes() == 0 || limits.GetRequestTimeoutMs() == 0 {
		return sessionFailure(conn, ack.SessionId, ack.ChosenMinor, l.pluginID, pb.SessionPhase_SESSION_PHASE_CONFIG, pb.FrameKind_FRAME_KIND_HELLO_ACK, pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "Bootstrap is missing valid phase or session limits", nil)
	}
	stop := withWatchdog(conn, time.Until(time.UnixMilli(boot.GetPreparationDeadlineUnixMs())))
	defer stop()
	preparedConfig, err := prepareComponentConfig(l, boot, root)
	if err != nil {
		failure := err.(*validate.Error)
		return sessionFailure(conn, ack.SessionId, ack.ChosenMinor, l.pluginID, pb.SessionPhase_SESSION_PHASE_CONFIG, pb.FrameKind_FRAME_KIND_UNSPECIFIED, failure.Code, failure.Message, err)
	}
	root.setConfig(preparedConfig, boot.GetConfigRevision())
	l.runtime.BindProfiles(&root.configState)
	if err := root.setProfileOverrides(l.runtime.ctx, boot.GetProfileOverridesJson()); err != nil {
		return sessionFailure(conn, ack.SessionId, ack.ChosenMinor, l.pluginID, pb.SessionPhase_SESSION_PHASE_CONFIG, pb.FrameKind_FRAME_KIND_HELLO_ACK, pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "invalid profile overrides", err)
	}
	l.runtime.Source = append(l.runtime.Source, slog.String("adapter_id", descriptor.GetAdapterId()))

	// 2. Send the prepared settings and adapter declaration to Core in REGISTER.
	// Include HTTP routes only after their listener starts.
	reg := buildRegister(&registration{}, string(preparedConfig.JSON), root.configSchemaHash())
	reg.Adapter = descriptor
	for _, correction := range preparedConfig.Corrections {
		reg.ConfigCorrections = append(reg.ConfigCorrections, &pb.ConfigCorrection{Path: correction.Path, Reason: string(correction.Reason), OriginalJson: string(correction.Old)})
	}
	if err := l.startHTTP(boot); err != nil {
		return sessionFailure(conn, ack.SessionId, ack.ChosenMinor, l.pluginID, pb.SessionPhase_SESSION_PHASE_REGISTER, pb.FrameKind_FRAME_KIND_REGISTER, pb.ErrorCode_ERROR_CODE_INTERNAL, "prepare HTTP listener failed", err)
	}
	if l.http != nil {
		appendHTTPRoutes(reg, l.http.routes)
		l.reportHTTP(reg)
	}
	frame, err := wire.ControlEnvelope(ack.SessionId, ack.ChosenMinor, l.pluginID, pb.FrameKind_FRAME_KIND_REGISTER, reg)
	if err != nil {
		return err
	}
	if err := conn.WriteFrame(frame); err != nil {
		if errors.Is(err, wire.ErrFrameTooLarge) {
			return sessionFailure(conn, ack.SessionId, ack.ChosenMinor, l.pluginID, pb.SessionPhase_SESSION_PHASE_REGISTER, pb.FrameKind_FRAME_KIND_REGISTER, pb.ErrorCode_ERROR_CODE_RESOURCE_EXHAUSTED, "registration exceeds 4 MiB", err)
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
func (r *adapterRuntime) OnStop(ctx context.Context) error {
	// 1. Block new starts and delivery for every account before waiting for any one account to stop.
	r.mu.Lock()
	r.stopping = true
	entries := make([]*adapterEntry, 0, len(r.instances))
	for _, entry := range r.instances {
		if entry.core != nil {
			entry.core.stopped.Store(true)
		}
		entries = append(entries, entry)
	}
	r.mu.Unlock()

	// 2. Stop the accounts outside the shared lock. Keep going if one fails so the others still get stopped.
	var errs []error
	for _, entry := range entries {
		if err := r.stopEntry(ctx, entry); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// stopEntry closes delivery and stops the platform under the instance lifecycle lock.
// It clears busy after Stop returns. On success it also clears instance and config. core and capabilities are preserved.
func (r *adapterRuntime) stopEntry(ctx context.Context, entry *adapterEntry) error {
	// 1. Close delivery for this account and hold its lifecycle lock so Start cannot replace it mid-stop.
	entry.lifecycle.Lock()
	defer entry.lifecycle.Unlock()
	r.mu.Lock()
	instance := entry.instance
	if instance == nil {
		r.mu.Unlock()
		return nil
	}
	entry.busy = true
	entry.core.stopped.Store(true)
	core := entry.core
	config := entry.config
	r.mu.Unlock()

	// 2. Let any menu callback finish before calling the platform's Stop.
	// Otherwise the callback could still update the account while it shuts down.
	core.commandSync.Lock()
	defer core.commandSync.Unlock()
	err := instance.Stop(ctx)

	// 3. Clear the account and its config only on success. If Stop fails, keep them for another stop attempt;
	// delivery remains closed.
	r.mu.Lock()
	entry.busy = false
	if err == nil {
		entry.instance = nil
		entry.config = nil
	}
	r.mu.Unlock()
	if err != nil {
		return errors.New(configSafeError(err, config))
	}
	return nil
}

// operationEntry finds the running instance for id and generation. If id was
// reused after a restart, a request with the old generation is rejected. A
// nonempty rpc must be supported by the instance. Hold r.mu from this check
// until the caller has copied the instance it needs.
func (r *adapterRuntime) operationEntry(id string, generation uint64, rpc string) (*adapterEntry, *pb.ErrorInfo) {
	entry := r.instances[id]
	if entry == nil {
		return nil, &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_NOT_FOUND, SafeMessage: "adapter instance not found"}
	}
	if entry.core != nil && entry.core.generation != generation {
		return nil, &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_UNAVAILABLE, SafeMessage: "adapter instance generation changed"}
	}
	if entry.busy || entry.instance == nil || entry.core.stopped.Load() {
		return nil, &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_UNAVAILABLE, SafeMessage: "adapter instance is not running"}
	}
	if !r.supportsOperation(entry.instance, entry.capabilities, rpc) {
		return nil, &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_UNSUPPORTED, SafeMessage: "adapter operation is not declared in the frozen registry"}
	}
	return entry, nil
}

// adapterResponse encodes the result and includes the safe error when encoding succeeds.
func adapterResponse(message proto.Message, safe *pb.ErrorInfo) wire.Response {
	payload, err := registry.EncodeProtoPayload(message)
	if err != nil {
		return dispatchError(pb.ErrorCode_ERROR_CODE_INTERNAL, err.Error())
	}
	return wire.Response{Payload: payload, Err: safe}
}

// history checks the live instance and chat type before an explicit pull.
func (r *adapterRuntime) history(ctx context.Context, in *wire.Inbound) wire.Response {
	// 1. Find the running instance named in the request.
	// Reject an old startup generation or a target in another account.
	q := new(pb.HistoryRequest)
	if err := registry.Decode(in.Payload, q); err != nil {
		return dispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, err.Error())
	}
	t := q.GetTarget()
	r.mu.Lock()
	entry, rejected := r.operationEntry(t.GetAdapterInstanceId(), q.InstanceGeneration, "")
	if rejected != nil {
		r.mu.Unlock()
		return wire.Response{Err: rejected}
	}
	instance := entry.instance
	r.mu.Unlock()
	if t.AdapterId != r.descriptor.AdapterID || t.AccountId != instance.Account().ID {
		return dispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "history target does not match instance")
	}

	// 2. Check whether the instance supports history for this type of chat.
	// A support query stops here and does not load records.
	reader, ok := instance.(adapter.HistoryReader)
	request := convert.HistoryPullFromProto(q)
	_, chat, _, _, err := message.ParseSID(request.Session)
	if err != nil {
		return dispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, err.Error())
	}
	supported := ok && reader.SupportsHistory(chat)
	if in.Target == wire.ServiceAdapterHistorySupport {
		return adapterResponse(&pb.HistoryPage{Supported: supported}, nil)
	}
	if !supported {
		return dispatchError(pb.ErrorCode_ERROR_CODE_UNSUPPORTED, "platform history is unsupported")
	}

	// 3. Pull through the verified instance and keep any page returned alongside a platform error.
	page, err := reader.PullHistory(ctx, request)
	return historyResponse(t, page, err)
}

// historyResponse keeps a partial platform page alongside its public error.
func historyResponse(t *pb.Target, page *history.Page, err error) wire.Response {
	var safe *errcode.Error
	if err != nil && !errors.As(err, &safe) {
		slog.Error("adapter history pull failed", "error", err)
		safe = errcode.Internal.New("adapter history pull failed")
	}
	if page == nil && safe != nil {
		return wire.Response{Err: convert.ErrorToProto(safe)}
	}
	if page == nil {
		return dispatchError(pb.ErrorCode_ERROR_CODE_INTERNAL, "missing platform history page")
	}
	result, err := convert.HistoryPageToProto(page, t)
	if err != nil {
		return dispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, err.Error())
	}
	result.Complete = result.Complete && safe == nil
	return adapterResponse(result, convert.ErrorToProto(safe))
}

// adapterServiceHandlers maps the fixed instance RPC names to their runtime handlers.
var adapterServiceHandlers = map[string]func(*adapterRuntime, context.Context, *wire.Inbound) wire.Response{
	wire.ServiceAdapterHistory:        (*adapterRuntime).history,
	wire.ServiceAdapterHistorySupport: (*adapterRuntime).history,
	wire.ServiceAdapterCheckMessage:   (*adapterRuntime).checkMessage,
	wire.ServiceAdapterOperations:     (*adapterRuntime).operations,
	wire.ServiceAdapterCommandMenu:    (*adapterRuntime).commandMenu,
	wire.ServiceAdapterInstanceStart:  (*adapterRuntime).startInstance,
	wire.ServiceAdapterInstanceStop:   (*adapterRuntime).stopInstance,
	wire.ServiceAdapterMediaRead:      (*adapterRuntime).readPlatformMedia,
	wire.ServiceAdapterCommandsSync:   (*adapterRuntime).syncCommands,
	wire.ServiceAdapterReadNodes:      (*adapterRuntime).readNodes,
	wire.ServiceAdapterAction:         (*adapterRuntime).invokeAction,
	wire.ServiceAdapterEdit:           (*adapterRuntime).editMessage,
	wire.ServiceAdapterDelete:         (*adapterRuntime).deleteMessages,
	wire.ServiceAdapterSend:           (*adapterRuntime).sendMessage,
}

// handle dispatches configuration calls and the fixed adapter instance RPCs.
func (r *adapterRuntime) handle(ctx context.Context, in *wire.Inbound) wire.Response {
	switch in.Target {
	case wire.ServiceConfigPrepare, wire.ServiceConfigApply, wire.ServiceConfigDiscard, wire.ServiceConfigStatus:
		return r.config.updateConfig(ctx, in)
	case wire.ServiceProfileSetOverrides:
		return r.config.changeProfileOverrides(ctx, in)
	}

	handler, ok := adapterServiceHandlers[in.Target]
	if !ok {
		return dispatchError(pb.ErrorCode_ERROR_CODE_NOT_FOUND, "adapter service not found")
	}

	return handler(r, ctx, in)
}

// startInstance starts the account requested by Core.
// If its settings are invalid, leave the running instance alone.
// If the platform fails to start, disable delivery and discard the settings
// for this attempt. On success, return the account ID and its capabilities.
func (r *adapterRuntime) startInstance(ctx context.Context, in *wire.Inbound) wire.Response {
	// 1. Require a valid generation and settings already prepared by Core.
	// On failure, return before changing runtime state.
	request := &pb.AdapterInstanceStartRequest{}
	if err := registry.Decode(in.Payload, request); err != nil {
		return dispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, err.Error())
	}
	if request.InstanceGeneration == 0 {
		return dispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "adapter instance generation is required")
	}

	// Core has already applied the account defaults and checked the fields.
	// Reject the request if we would have to change those settings here.
	// Do not run the plugin loader for an account.
	raw := []byte(request.ConfigJson)
	accountConfig, err := registry.PrepareConfig(ctx, nil, r.config.binding.Resources.AdapterConfigSchema, raw, true)
	if err != nil {
		failure := err.(*validate.Error)
		if failure.Code == pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION {
			return dispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "adapter instance configuration is not prepared")
		}
		return dispatchError(failure.Code, failure.Message)
	}

	// 2. Take the account's lifecycle lock, then reject shutdown or a
	// duplicate start. Release r.mu while waiting for that lock because the
	// current Start or Stop needs r.mu to finish.
	r.mu.Lock()
	if r.stopping {
		r.mu.Unlock()
		return dispatchError(pb.ErrorCode_ERROR_CODE_UNAVAILABLE, "adapter runtime is stopping")
	}
	entry := r.instances[request.InstanceId]
	if entry == nil {
		entry = &adapterEntry{}
		r.instances[request.InstanceId] = entry
	}
	r.mu.Unlock()

	// Another call could start the account or shut down the runtime
	// while we wait. Check both again after taking the instance lock.
	entry.lifecycle.Lock()
	defer entry.lifecycle.Unlock()
	r.mu.Lock()
	if r.stopping {
		r.mu.Unlock()
		return dispatchError(pb.ErrorCode_ERROR_CODE_UNAVAILABLE, "adapter runtime is stopping")
	}
	if entry.instance != nil {
		r.mu.Unlock()
		return dispatchError(pb.ErrorCode_ERROR_CODE_ALREADY_EXISTS, "adapter instance already started")
	}

	// 3. Call the platform outside r.mu so Start can use the Core client.
	// If Start fails, disable this client's delivery and clear the account
	// settings. Do not register a running instance.
	core := &adapterCore{runtime: r, instanceID: request.InstanceId, generation: request.InstanceGeneration}
	entry.busy = true
	entry.core = core
	entry.config = []byte(request.ConfigJson) // Keep our own copy for error redaction.
	r.mu.Unlock()

	start := adapter.StartRequest{
		InstanceID: request.InstanceId, ConfigJSON: raw, Cursor: request.Cursor,
		Config: config.Config(accountConfig.Config), DataDir: registry.DataDir(ctx),
	}
	instance, err := r.adapter.Start(ctx, start, core)
	r.mu.Lock()
	entry.busy = false
	if err != nil {
		core.stopped.Store(true)
		entry.config = nil
		r.mu.Unlock()
		code := pb.ErrorCode_ERROR_CODE_INTERNAL
		message := configSafeError(err, []byte(request.ConfigJson))
		var public *errcode.Error
		if errors.As(err, &public) {
			code = pb.ErrorCode(public.Code)
			// The response carries the code separately.
			message = strings.TrimPrefix(message, public.Code.String()+": ")
		}
		return dispatchError(code, message)
	}

	// 4. Only after Start succeeds, publish the running instance and its capabilities together.
	// Return the account details to Core.
	entry.instance = instance
	entry.capabilities = r.instanceCapabilities(request.InstanceId, instance)
	capabilities := entry.capabilities
	r.mu.Unlock()
	account := instance.Account()
	core.connection.Lock()
	core.account.Store(&account.ID)
	response := &pb.AdapterInstanceStartResponse{AccountId: account.ID, Capabilities: capabilities, ConnectionError: core.reconnect}
	core.connection.Unlock()
	if controller, ok := instance.(adapter.CommandMenuController); ok && r.supportsOperation(instance, capabilities, adapterops.MenuRPC) {
		config := controller.CommandMenuConfig()
		response.CommandMenu = &pb.CommandMenuConfig{AutoSyncCommands: config.AutoSyncCommands, ClearCommandsOnDisable: config.ClearCommandsOnDisable}
	}
	if account.DisplayName != "" {
		response.AccountDisplayName = &account.DisplayName
	}
	if account.Username != "" {
		response.AccountUsername = &account.Username
	}
	return adapterResponse(response, nil)
}

// stopInstance stops the specified instance and retains its state if platform Stop fails.
func (r *adapterRuntime) stopInstance(ctx context.Context, in *wire.Inbound) wire.Response {
	request := &pb.AdapterInstanceStopRequest{}
	if err := registry.Decode(in.Payload, request); err != nil {
		return dispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, err.Error())
	}
	r.mu.Lock()
	entry, ok := r.instances[request.InstanceId]
	r.mu.Unlock()
	if !ok {
		return dispatchError(pb.ErrorCode_ERROR_CODE_NOT_FOUND, "adapter instance not found")
	}
	if err := r.stopEntry(ctx, entry); err != nil {
		return dispatchError(pb.ErrorCode_ERROR_CODE_INTERNAL, err.Error())
	}
	return adapterResponse(&pb.AdapterInstanceStopResponse{}, nil)
}

// readPlatformMedia returns a platform file chunk, its next offset and any safe platform error.
func (r *adapterRuntime) readPlatformMedia(ctx context.Context, in *wire.Inbound) wire.Response {
	// 1. Reject reads outside the chunk limit or meant for an old instance. Keep the matched reader and its redaction settings.
	request := &pb.AdapterMediaReadRequest{}
	if err := registry.Decode(in.Payload, request); err != nil {
		return dispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, err.Error())
	}
	if request.Length == 0 || request.Length > wire.MaxMediaChunk {
		return dispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "invalid media read length")
	}
	r.mu.Lock()
	entry, safe := r.operationEntry(request.InstanceId, request.InstanceGeneration, adapterops.MediaReadRPC)
	if safe != nil {
		r.mu.Unlock()
		return wire.Response{Err: safe}
	}
	source, supported := entry.instance.(adapter.PlatformFileReader)
	config := entry.config
	r.mu.Unlock()
	if !supported {
		return dispatchError(pb.ErrorCode_ERROR_CODE_UNSUPPORTED, "adapter instance does not support media reads")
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
		return adapterResponse(&pb.AdapterMediaReadResponse{Data: data, NextOffset: next, Eof: eof}, &pb.ErrorInfo{Code: code, SafeMessage: configSafeError(errors.New(message), config)})
	}
	return adapterResponse(&pb.AdapterMediaReadResponse{Data: data, NextOffset: next, Eof: eof}, nil)
}

// syncCommands serializes command synchronization with other menu operations on the instance.
func (r *adapterRuntime) syncCommands(ctx context.Context, in *wire.Inbound) wire.Response {
	// 1. Select the current instance and its shared menu lock after checking synchronization eligibility.
	request := &pb.AdapterCommandsSyncRequest{}
	if err := registry.Decode(in.Payload, request); err != nil {
		return dispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, err.Error())
	}
	r.mu.Lock()
	entry, rejected := r.operationEntry(request.InstanceId, request.InstanceGeneration, adapterops.SyncRPC)
	if rejected != nil {
		r.mu.Unlock()
		return wire.Response{Err: rejected}
	}
	core := entry.core
	r.mu.Unlock()

	// 2. After the previous callback returns, recheck cancellation and that the instance is still current.
	core.commandSync.Lock()
	defer core.commandSync.Unlock()
	if err := ctx.Err(); err != nil {
		code := pb.ErrorCode_ERROR_CODE_CANCELLED
		if errors.Is(err, context.DeadlineExceeded) {
			code = pb.ErrorCode_ERROR_CODE_DEADLINE_EXCEEDED
		}
		return dispatchError(code, err.Error())
	}
	r.mu.Lock()
	if entry.core != core || entry.busy || entry.instance == nil || core.stopped.Load() {
		r.mu.Unlock()
		return dispatchError(pb.ErrorCode_ERROR_CODE_UNAVAILABLE, "adapter instance is not running")
	}
	synchronizer, supported := entry.instance.(adapter.CommandSynchronizer)
	r.mu.Unlock()
	if !supported {
		return dispatchError(pb.ErrorCode_ERROR_CODE_UNSUPPORTED, "adapter instance does not support command synchronization")
	}

	// 3. Keep the menu lock while running platform code outside the shared state lock.
	safe := synchronizer.SyncCommands(ctx, convert.CommandMenuFromProto(request.Commands))
	return adapterResponse(&pb.AdapterCommandsSyncResponse{}, convert.ErrorToProto(safe))
}

// readNodes validates a forwarded message's account and returns its nodes with any platform error.
func (r *adapterRuntime) readNodes(ctx context.Context, in *wire.Inbound) wire.Response {
	// 1. Authorize the read against one running instance. The request generation, chat and reference must match it.
	request := &pb.AdapterReadNodesRequest{}
	if err := registry.Decode(in.Payload, request); err != nil {
		return dispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, err.Error())
	}
	r.mu.Lock()
	entry, rejected := r.operationEntry(request.InstanceId, request.InstanceGeneration, adapterops.NodesRPC)
	if rejected != nil {
		r.mu.Unlock()
		return wire.Response{Err: rejected}
	}
	instance := entry.instance
	reader, supported := instance.(adapter.NodesReader)
	r.mu.Unlock()
	if !supported {
		return dispatchError(pb.ErrorCode_ERROR_CODE_UNSUPPORTED, "adapter instance does not support node reads")
	}

	// Check ownership on the captured account, not whatever is currently registered under its name.
	target := request.Target
	if target.GetAdapterInstanceId() != request.InstanceId || target.GetAccountId() != instance.Account().ID || target.GetAdapterId() != r.descriptor.AdapterID || target.GetChatId() == "" {
		return dispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "node target does not match instance")
	}
	if err := validate.ReadNodes(request.Segment); err != nil {
		return dispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, err.Error())
	}

	// 2. Fetch nodes through that account and return any recovered nodes with the platform error.
	decoded := convert.ChainFromProto(&pb.MessageChain{Segments: []*pb.Segment{{Data: &pb.Segment_Forward{Forward: request.Segment}}}}, target)[0].(message.ForwardSegment)
	nodes, safe := reader.ReadNodes(ctx, convert.SessionFromProto(target), decoded)
	chain, err := convert.ChainToProto(message.Chain{message.ForwardSegment{Items: nodes}}, target)
	if err != nil {
		return dispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, err.Error())
	}
	return adapterResponse(&pb.ReadNodesResponse{Items: chain.Segments[0].GetForward().Items}, convert.ErrorToProto(safe))
}

// invokeAction executes a platform action on the selected instance and returns any JSON result with the safe error.
func (r *adapterRuntime) invokeAction(ctx context.Context, in *wire.Inbound) wire.Response {
	request := &pb.AdapterActionRequest{}
	if err := registry.Decode(in.Payload, request); err != nil {
		return dispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, err.Error())
	}
	r.mu.Lock()
	entry, rejected := r.operationEntry(request.InstanceId, request.InstanceGeneration, "")
	if rejected != nil {
		r.mu.Unlock()
		return wire.Response{Err: rejected}
	}
	instance := entry.instance
	r.mu.Unlock()
	result, safe := r.adapter.Action(instance, ctx, convert.SessionFromProto(request.Target), request.Name, request.Version, json.RawMessage(request.ParamsJson))
	if len(result) == 0 && safe != nil {
		return wire.Response{Err: convert.ErrorToProto(safe)}
	}
	return adapterResponse(&pb.ActionResponse{ResultJson: string(result)}, convert.ErrorToProto(safe))
}

// editMessage edits on the current instance generation and returns the receipt with any platform error.
func (r *adapterRuntime) editMessage(ctx context.Context, in *wire.Inbound) wire.Response {
	request := &pb.AdapterEditRequest{}
	if err := registry.Decode(in.Payload, request); err != nil {
		return dispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, err.Error())
	}
	r.mu.Lock()
	entry, rejected := r.operationEntry(request.InstanceId, request.InstanceGeneration, adapterops.EditRPC)
	if rejected != nil {
		r.mu.Unlock()
		return wire.Response{Err: rejected}
	}
	editor, supported := entry.instance.(adapter.Editor)
	r.mu.Unlock()
	if !supported {
		return dispatchError(pb.ErrorCode_ERROR_CODE_UNSUPPORTED, "adapter instance does not support message editing")
	}

	result, safe := editor.Edit(ctx, convert.SessionFromProto(request.Target), request.PlatformMessageId, convert.ChainFromProto(request.Chain, request.Target))
	if result == nil {
		return wire.Response{Err: convert.ErrorToProto(safe)}
	}

	encoded, err := convert.SendResultToProto(result, request.Target)
	if err != nil {
		return dispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, err.Error())
	}
	return adapterResponse(encoded, convert.ErrorToProto(safe))
}

// deleteMessages verifies the account and retracts messages on the current instance generation.
func (r *adapterRuntime) deleteMessages(ctx context.Context, in *wire.Inbound) wire.Response {
	request := &pb.AdapterDeleteRequest{}
	if err := registry.Decode(in.Payload, request); err != nil {
		return dispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, err.Error())
	}
	r.mu.Lock()
	entry, rejected := r.operationEntry(request.InstanceId, request.InstanceGeneration, adapterops.DeleteRPC)
	if rejected != nil {
		r.mu.Unlock()
		return wire.Response{Err: rejected}
	}
	instance := entry.instance
	r.mu.Unlock()

	// Check the account on the instance the request is about to use, not on a replacement.
	if instance.Account().ID != request.Target.GetAccountId() {
		return dispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "target adapter or account does not match instance")
	}
	deleter, supported := instance.(adapter.Deleter)
	if !supported {
		return dispatchError(pb.ErrorCode_ERROR_CODE_UNSUPPORTED, "adapter instance does not support message deletion")
	}

	result, safe := deleter.Delete(ctx, convert.SessionFromProto(request.Target), request.PlatformMessageIds)
	if result == nil {
		return wire.Response{Err: convert.ErrorToProto(safe)}
	}
	return adapterResponse(convert.DeleteResultToProto(result, request.Target), convert.ErrorToProto(safe))
}

// sendMessage uses the frozen adapter registry to send and returns the receipt with any platform error.
func (r *adapterRuntime) sendMessage(ctx context.Context, in *wire.Inbound) wire.Response {
	request := &pb.AdapterSendRequest{}
	if err := registry.Decode(in.Payload, request); err != nil {
		return dispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, err.Error())
	}
	r.mu.Lock()
	entry, rejected := r.operationEntry(request.InstanceId, request.InstanceGeneration, "")
	if rejected != nil {
		r.mu.Unlock()
		return wire.Response{Err: rejected}
	}
	instance := entry.instance
	r.mu.Unlock()

	result, safe := registry.SendAdapterMessage(r.adapter, instance, ctx, request.Target, request.Chain)
	if result == nil {
		return wire.Response{Err: convert.ErrorToProto(safe)}
	}

	// Keep the receipt on error so the caller can tell which parts went through.
	encoded, err := convert.SendResultToProto(result, request.Target)
	if err != nil {
		return dispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, err.Error())
	}
	return adapterResponse(encoded, convert.ErrorToProto(safe))
}

// instanceCapabilities copies the frozen production capabilities or derives fixture capabilities.
func (r *adapterRuntime) instanceCapabilities(id string, instance adapter.Instance) []*pb.Capability {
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
	for _, entry := range configured {
		if entry.Name == adapterops.MediaCapability {
			continue
		}
		capability := &pb.Capability{Name: entry.Name, Version: entry.Version, Supported: entry.Supported}
		if entry.TextLimit != 0 {
			capability.TextLimit = &pb.TextLimit{Max: entry.TextLimit, Unit: pb.TextUnit(entry.TextUnit)}
		}
		capabilities = append(capabilities, capability)
	}
	if _, ok := instance.(adapter.PlatformFileReader); ok {
		capabilities = append(capabilities, &pb.Capability{Name: adapterops.MediaCapability, Version: adapterops.Version, Supported: true})
	}
	return capabilities
}

// call sends a Core service request on an active adapter Session and decodes a successful result.
func (c *adapterCore) call(ctx context.Context, target string, request, response proto.Message) error {
	a := c.runtime.activation
	if !a.ready.Load() || a.stopping.Load() {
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
func (c *adapterCore) Emit(ctx context.Context, ev *message.Event, options ...adapter.EmitOption) (bool, error) {
	admissions, err := c.EmitBatch(ctx, []*message.Event{ev}, options...)
	if err != nil {
		return false, err
	}
	return admissions[0], nil
}

// EmitBatch submits the nonempty event list for one platform update.
//
//	accepted, err := core.EmitBatch(ctx, events, adapter.Cursor(next))
//
// A supplied cursor is committed with the observations before queue
// admission. An omitted cursor preserves the stored position; a present
// empty value clears it. Success returns one flag per input event in order.
// A false flag does not undo the commit and must not trigger a replay.
//
// An empty batch returns [errcode.InvalidArgument]. Delivery before account
// verification or after Stop returns [errcode.FailedPrecondition]. A failed
// RPC returns no admission vector, not a guarantee that Core did not commit.
//
// See [Resume reception].
//
// [Resume reception]: https://alonabot.github.io/en/docs/develop/adapter#resume-reception
func (c *adapterCore) EmitBatch(ctx context.Context, events []*message.Event, options ...adapter.EmitOption) ([]bool, error) {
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
func (c *adapterCore) SaveCursor(ctx context.Context, cursor []byte) error {
	if c.stopped.Load() {
		return &errcode.Error{Code: errcode.FailedPrecondition, Message: "adapter instance has stopped"}
	}
	return c.call(ctx, wire.ServiceCoreAdapterCursor, &pb.AdapterCursorRequest{InstanceId: c.instanceID, InstanceGeneration: c.generation, Cursor: cursor}, &pb.AdapterCursorResponse{})
}

// ReadMedia reads a chunk and returns its bytes, next offset and end-of-file flag.
func (c *adapterCore) ReadMedia(ctx context.Context, token string, offset uint64, length uint32) ([]byte, uint64, bool, error) {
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
func (c *adapterCore) ReportFailure(ctx context.Context, safe *errcode.Error) error {
	c.stopped.Store(true)
	return c.call(ctx, wire.ServiceCoreAdapterStatus, &pb.AdapterStatusRequest{InstanceId: c.instanceID, InstanceGeneration: c.generation, State: pb.AdapterInstanceState_ADAPTER_INSTANCE_STATE_FAILED, SafeError: convert.ErrorToProto(safe)}, &pb.AdapterStatusResponse{})
}

// ReportConnection reports a lost or restored platform connection to Core.
// Before the account is verified, it keeps the error for the start response.
func (c *adapterCore) ReportConnection(ctx context.Context, safe *errcode.Error) error {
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
func (c *adapterCore) MediaURL(ctx context.Context, token, baseURL string) (string, time.Time, error) {
	if c.stopped.Load() {
		return "", time.Time{}, &errcode.Error{Code: errcode.FailedPrecondition, Message: "adapter instance has stopped"}
	}
	response := &pb.MediaURLResponse{}
	if err := c.call(ctx, wire.ServiceMediaURL, &pb.MediaURLRequest{Token: token, BaseUrl: baseURL}, response); err != nil {
		return "", time.Time{}, err
	}
	return response.Url, time.UnixMilli(response.ExpiresAtUnixMs), nil
}

// configSafeError removes raw documents and their string values, longest first
// so a shorter value cannot expose a suffix of a longer secret.
func configSafeError(err error, configs ...[]byte) string {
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
	for _, config := range configs {
		collect(string(config))
		var value any
		if json.Unmarshal(config, &value) == nil {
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
