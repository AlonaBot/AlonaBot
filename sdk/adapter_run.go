package sdk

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
	"github.com/AlonaBot/AlonaBot/internal/componentresources"
	"github.com/AlonaBot/AlonaBot/internal/inproc"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"github.com/AlonaBot/AlonaBot/sdk/adapter"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/internal/convert"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
	"github.com/AlonaBot/AlonaBot/sdk/message"
	"google.golang.org/protobuf/proto"
)

// adapterBinding 保留宿主所需的实例入口，业务实现始终来自类型化注册表。
type adapterBinding interface {
	registry.AdapterDispatchSource[adapter.Instance]
	Owner() any
	Freeze() (*adapter.Descriptor, error)
	Start(context.Context, adapter.StartRequest, adapter.Core) (adapter.Instance, error)
	Action(adapter.Instance, context.Context, string, string, uint32, json.RawMessage) (json.RawMessage, *errcode.Error)
}

// adapterRuntime 按实例串行化启停；全局状态锁只保护登记，不跨平台操作持有。
// Session 生命周期沿用 activation；每个实例 Core 客户端独立关闭交付入口。
type adapterRuntime struct {
	fixture            *inproc.AdapterFixture
	activation         *activation // Session.Start 前发布，提供出站停止门禁
	adapter            adapterBinding
	descriptor         *adapter.Descriptor
	protocolDescriptor *pb.AdapterDescriptor
	config             *Plugin
	mu                 sync.Mutex // 保护实例登记、状态与配置
	stopping           bool       // 与停止快照一起在 mu 下发布，阻止已准入但尚未执行的 Start
	instances          map[string]*adapterEntry
	session            *wire.Session // Session.Start 前赋值，此后保持不变
}

// AdapterConfig 让 Adapter 复用 Plugin 的组件配置读取与变更回调。
type AdapterConfig interface {
	// PluginConfig 返回构造期登记完成的配置对象，供 Start 和热更新回调读取。
	PluginConfig() *Plugin
}

// adapterEntry 保留实例状态与脱敏配置，生命周期操作由本实例锁串行化。
// busy、config、instance、capabilities 与 core 由 adapterRuntime.mu 保护。
type adapterEntry struct {
	lifecycle    sync.Mutex // 只串行化本实例的 Start 与 Stop，不阻塞其他实例
	busy         bool       // 正在启动或停止，由 adapterRuntime.mu 保护
	config       []byte     // 错误脱敏所需配置，由 adapterRuntime.mu 保护
	instance     adapter.Instance
	capabilities []*pb.Capability // 生产 Session 复制冻结声明，发布后只读；fixture 可显式覆盖。
	core         *adapterCore
}

type adapterCore struct {
	runtime     *adapterRuntime
	instanceID  string
	generation  uint64
	stopped     atomic.Bool // 停止或报告失败后锁存，阻止新的交付
	commandSync sync.Mutex  // 覆盖本次运行的实际菜单回调，RPC 到期后仍持有。
}

// RunAdapter 作为 Adapter 进程的 main 入口，复用插件的锁、握手、激活与停止状态机。
func RunAdapter[I adapter.Instance](a adapter.Adapter[I]) error {
	binding, ok := componentresources.Standalone()
	if !ok {
		return missingResources(inproc.AdapterEntry(a))
	}
	return runAdapterProcess(adapter.Bind(a), binding)
}

// runAdapterProcess 从独立进程的启动环境取得连接参数，使用已选定的资源绑定。
func runAdapterProcess(a adapterBinding, binding componentresources.Binding) error {
	setupLogging()
	l, err := readLaunch()
	if err != nil {
		return err
	}
	return runAdapterSession(a, l, binding, nil)
}

// runAdapterSession 冻结本次声明和分发，再准备配置、注册并服务到停止；fixture 仅补充测试声明。
// 冻结或编码失败时认证后回报注册诊断，在运行锁与业务准备之前结束。
func runAdapterSession(a adapterBinding, l launch, binding componentresources.Binding, fixture *inproc.AdapterFixture) (err error) {
	// 1. 冻结并编码 Session 声明，失败时仅认证并报告注册错误。
	if fixture != nil && fixture.Declarations != nil {
		registry.SetAdapterFixtureDeclarations(a, fixture.Declarations)
	}
	descriptor, err := a.Freeze()
	if err != nil {
		return reportAdapterDescriptorFailure(l, err)
	}

	encodedDescriptor, err := convert.DescriptorToProto(&convert.Descriptor{AdapterID: descriptor.AdapterID, Formats: descriptor.Formats, Combinations: descriptor.Combinations, Capabilities: descriptor.Capabilities, Extensions: descriptor.Extensions, Permissions: descriptor.Permissions, Events: descriptor.Events, Actions: descriptor.Actions})
	if err != nil {
		return reportAdapterDescriptorFailure(l, err)
	}

	// 2. 取得运行锁，收集本次启动的配置和 HTTP 路由。
	lock, err := acquireRuntimeLock(l.runtimeLockPath)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, lock.Unlock()) }()
	l.runtime = newComponentSession(l.inProcess)
	defer func() { err = errors.Join(err, l.runtime.close()) }()

	// 配置对象可由 Adapter 构造期持有并在 Start 中读取。
	owner := a.Owner()
	var configuration *Plugin
	if configurable, ok := owner.(AdapterConfig); ok {
		configuration = configurable.PluginConfig()
	} else {
		configuration = NewPlugin()
	}
	configuration.bindResources(binding)

	routes := &adapterHTTPRegistration{registry.NewAdapterHTTPState()}
	if registrar, ok := owner.(adapter.HTTPRegistrar); ok {
		registrar.RegisterHTTP(routes)
	}
	registry.FreezeHTTP(routes)
	httpRoutes, err := registry.CollectHTTP(routes)
	if err != nil {
		return fmt.Errorf("invalid adapter HTTP registration: %w", err)
	}
	if err := errors.Join(configuration.errs...); err != nil {
		return err
	}
	configuration.freeze()

	l.http = newHTTPListener(httpRoutes, l.runtime)
	defer func() { l.closeHTTP(time.Now().Add(onStopBudget)) }()

	// 3. 正常路径完成认证握手，再准备配置与注册，由 Core 确认准备结果。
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

	// 4. 复用激活与停止回调，仅将业务处理器替换成实例服务。
	runtime := &adapterRuntime{fixture: fixture, adapter: a, descriptor: descriptor, protocolDescriptor: encodedDescriptor, config: configuration, instances: make(map[string]*adapterEntry)}
	active := &activation{l: l, ack: ack, onStop: runtime.OnStop, readyCh: make(chan struct{}), failErr: make(chan error, 1), finished: make(chan struct{})}
	active.lifetime, active.stopLifetime = context.WithCancel(l.runtime.ctx)
	limits := ack.GetBootstrap().GetSessionLimits()
	active.sess = wire.New(conn, wire.Options{Local: pb.InitiatorSide_INITIATOR_SIDE_PLUGIN, SessionID: ack.GetSessionId(), ProtocolMinor: ack.GetChosenMinor(), SourcePluginID: l.pluginID,
		Handler: l.runtime.handler(runtime.handle), Admit: active.admit, Control: active.control, MaxInflight: int(limits.GetMaxInflight()), MaxBytes: int64(limits.GetMaxPayloadBytes()), DefaultDeadline: time.Duration(limits.GetRequestTimeoutMs()) * time.Millisecond})
	runtime.activation = active
	runtime.session = active.sess
	if l.http != nil {
		l.http.activate(active)
	}
	l.runtime.active.Store(active)
	active.sess.Start() // 回调使用的 Session 指针先发布，再启动读循环。
	if err := active.waitReady(); err != nil {
		return err
	}
	return serve(active.sess, active)
}

// reportAdapterDescriptorFailure 仅为注册诊断建立认证连接，向 Core 发送安全消息，返回完整的本地原因。
// 拨号或认证失败时合并原始声明错误；不进入运行锁、配置、HTTP 或平台准备。
func reportAdapterDescriptorFailure(l launch, cause error) (err error) {
	// 1. 建立供认证使用的临时 Session 状态与传输，退出时释放。
	l.runtime = newComponentSession(l.inProcess)
	defer func() { err = errors.Join(err, l.runtime.close()) }()
	conn, err := dial(l)
	if err != nil {
		return errors.Join(cause, err)
	}

	// 2. 通过现有身份和 Secret 完成握手，复用协商出的 Session 身份。
	ack, err := clientHandshake(conn, l)
	if err != nil {
		return errors.Join(cause, err, conn.Close())
	}

	// 3. 保留聚合错误中的类型化分类；类型推导等声明错误按 INVALID_ARGUMENT 报告。
	code := pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT
	var failure *validate.Error
	if errors.As(cause, &failure) {
		code = failure.Code
	}
	return sessionFailure(conn, ack.GetSessionId(), ack.GetChosenMinor(), l.pluginID,
		pb.SessionPhase_SESSION_PHASE_REGISTER, pb.FrameKind_FRAME_KIND_REGISTER, code, "invalid adapter descriptor", cause)
}

// prepareAdapter 准备组件配置并注册冻结的协议描述，收到 PREPARED 后返回；失败只回报安全消息。
func prepareAdapter(conn *wire.Conn, l launch, ack *pb.HelloAck, descriptor *pb.AdapterDescriptor, root *Plugin) error {
	boot := ack.GetBootstrap()
	limits := boot.GetSessionLimits()

	// 1. 在既有配置阶段预算内准备组件配置，账号配置继续在实例启动时交付。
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
	l.runtime.plugin = root
	if err := root.setProfileOverrides(l.runtime.ctx, boot.GetProfileOverridesJson()); err != nil {
		return sessionFailure(conn, ack.SessionId, ack.ChosenMinor, l.pluginID, pb.SessionPhase_SESSION_PHASE_CONFIG, pb.FrameKind_FRAME_KIND_HELLO_ACK, pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "invalid profile overrides", err)
	}
	l.runtime.source = append(l.runtime.source, slog.String("adapter_id", descriptor.GetAdapterId()))
	reg := buildRegister(&registration{}, string(preparedConfig.JSON), root.binding.Resources.ConfigSchema)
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

	// 2. 读取 Core 的准备结果：PREPARED 继续，SessionError 转为错误返回。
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
		return &Error{Code: errcode.Code(validate.PublicCode(frame.GetError().GetCode())), Message: frame.GetError().GetSafeMessage()}
	default:
		return fmt.Errorf("unexpected %s during adapter preparation", frame.GetKind())
	}
}

// OnStop 拒绝新实例启动，锁存已登记实例的停止标记，依次请求平台停止并汇总错误。
func (r *adapterRuntime) OnStop(ctx context.Context) error {
	// 1. 先禁止新的启动和交付，取得当前实例快照。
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

	// 2. 在全局锁外逐个停止实例，让各实例自行排空正在运行的菜单回调。
	var errs []error
	for _, entry := range entries {
		if err := r.stopEntry(ctx, entry); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// stopEntry 在实例生命周期锁内关闭交付入口并停止平台。失败时恢复 busy，
// 保留 instance 与 config 供再次停止；成功时清除这两项，core 和 capabilities 保留原值。
func (r *adapterRuntime) stopEntry(ctx context.Context, entry *adapterEntry) error {
	// 1. 在状态锁内取得实例并关闭本次交付，再释放全局锁。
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

	// 2. 停止前等菜单回调实际结束，避免旧回调覆盖重建实例的菜单。
	core.commandSync.Lock()
	defer core.commandSync.Unlock()
	err := instance.Stop(ctx)

	// 3. 按停止结果更新登记，平台错误脱敏后返回。
	r.mu.Lock()
	entry.busy = false
	if err == nil {
		entry.instance = nil
		entry.config = nil
	}
	r.mu.Unlock()
	if err != nil {
		return errors.New(adapterSafeError(err, config))
	}
	return nil
}

// operationEntry 在持有 r.mu 时核对代次与冻结的具体 RPC 资格；空 rpc 只核对实例就绪。
// 调用方须在释放锁前保存本次执行对象。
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

// adapterResponse 封装 Adapter 结果，编码成功时原样附带同时返回的安全错误。
func adapterResponse(message proto.Message, safe *pb.ErrorInfo) wire.Response {
	payload, err := registry.EncodeProtoPayload(message)
	if err != nil {
		return dispatchError(pb.ErrorCode_ERROR_CODE_INTERNAL, err.Error())
	}
	return wire.Response{Payload: payload, Err: safe}
}

// adapterServiceHandlers 将已声明的固定实例 RPC 映射到各自的处理入口。
var adapterServiceHandlers = map[string]func(*adapterRuntime, context.Context, *wire.Inbound) wire.Response{
	wire.ServiceAdapterCheckMessage:  (*adapterRuntime).checkMessage,
	wire.ServiceAdapterOperations:    (*adapterRuntime).operations,
	wire.ServiceAdapterCommandMenu:   (*adapterRuntime).commandMenu,
	wire.ServiceAdapterInstanceStart: (*adapterRuntime).startInstance,
	wire.ServiceAdapterInstanceStop:  (*adapterRuntime).stopInstance,
	wire.ServiceAdapterMediaRead:     (*adapterRuntime).readPlatformMedia,
	wire.ServiceAdapterCommandsSync:  (*adapterRuntime).syncCommands,
	wire.ServiceAdapterReadNodes:     (*adapterRuntime).readNodes,
	wire.ServiceAdapterAction:        (*adapterRuntime).invokeAction,
	wire.ServiceAdapterEdit:          (*adapterRuntime).editMessage,
	wire.ServiceAdapterDelete:        (*adapterRuntime).deleteMessages,
	wire.ServiceAdapterSend:          (*adapterRuntime).sendMessage,
}

// handle 将固定服务分派给组件配置或 Adapter 实例处理入口。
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

// startInstance 通过生命周期锁启动指定代次，成功后发布实例、冻结能力与账号元数据。
// 启动失败时清除配置并关闭该代次的交付入口，实例不进入运行态。
func (r *adapterRuntime) startInstance(ctx context.Context, in *wire.Inbound) wire.Response {
	// 1. 解码实例身份与代次，在运行状态锁内取得唯一生命周期对象。
	request := &pb.AdapterInstanceStartRequest{}
	if err := decodeInvocation(in.Payload, request); err != nil {
		return dispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, err.Error())
	}
	if request.InstanceGeneration == 0 {
		return dispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "adapter instance generation is required")
	}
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

	// 2. 同实例启停串行化；取得生命周期锁后重新核对停机与已有实例。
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

	// 3. 先发布启动中的 Core 入口，在状态锁外验证凭证并启动平台。
	core := &adapterCore{runtime: r, instanceID: request.InstanceId, generation: request.InstanceGeneration}
	entry.busy = true
	entry.core = core
	entry.config = []byte(request.ConfigJson)
	r.mu.Unlock()
	instance, err := r.adapter.Start(ctx, adapter.StartRequest{InstanceID: request.InstanceId, ConfigJSON: []byte(request.ConfigJson), Cursor: request.Cursor}, core)
	r.mu.Lock()
	entry.busy = false
	if err != nil {
		core.stopped.Store(true)
		entry.config = nil
		r.mu.Unlock()
		code := pb.ErrorCode_ERROR_CODE_INTERNAL
		var public *Error
		if errors.As(err, &public) {
			code = pb.ErrorCode(public.Code)
		}
		return dispatchError(code, adapterSafeError(err, []byte(request.ConfigJson)))
	}

	// 4. 将实例与冻结能力一起发布，再在锁外返回平台验证的账号元数据。
	entry.instance = instance
	entry.capabilities = r.instanceCapabilities(request.InstanceId, instance)
	capabilities := entry.capabilities
	r.mu.Unlock()
	account := instance.Account()
	response := &pb.AdapterInstanceStartResponse{AccountId: account.ID, Capabilities: capabilities}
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

// stopInstance 按实例 ID 关闭交付入口并停止平台实例，保留失败状态供停止流程处理。
func (r *adapterRuntime) stopInstance(ctx context.Context, in *wire.Inbound) wire.Response {
	request := &pb.AdapterInstanceStopRequest{}
	if err := decodeInvocation(in.Payload, request); err != nil {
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

// readPlatformMedia 读取当前代次的平台文件，保留部分数据、偏移量和脱敏后的平台错误。
func (r *adapterRuntime) readPlatformMedia(ctx context.Context, in *wire.Inbound) wire.Response {
	// 1. 核对读取范围及实例代次，在锁内取得媒体来源和用于脱敏的配置。
	request := &pb.AdapterMediaReadRequest{}
	if err := decodeInvocation(in.Payload, request); err != nil {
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

	// 2. 在状态锁外读取平台媒体，回传偏移和部分结果。
	data, next, eof, err := source.ReadPlatformFile(ctx, request.FileId, request.Offset, request.Length)
	if err != nil {
		code := pb.ErrorCode_ERROR_CODE_UNAVAILABLE
		message := err.Error()
		var public *Error
		if errors.As(err, &public) {
			code = validate.PublicCode(pb.ErrorCode(public.Code))
			message = public.Message
		}
		return adapterResponse(&pb.AdapterMediaReadResponse{Data: data, NextOffset: next, Eof: eof}, &pb.ErrorInfo{Code: code, SafeMessage: adapterSafeError(errors.New(message), config)})
	}
	return adapterResponse(&pb.AdapterMediaReadResponse{Data: data, NextOffset: next, Eof: eof}, nil)
}

// syncCommands 串行同步平台命令，取得菜单锁后再次核对取消和实例代次。
func (r *adapterRuntime) syncCommands(ctx context.Context, in *wire.Inbound) wire.Response {
	// 1. 核对实例当前代次和命令同步资格，并取得当前实例的菜单锁。
	request := &pb.AdapterCommandsSyncRequest{}
	if err := decodeInvocation(in.Payload, request); err != nil {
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

	// 2. 等待上一菜单回调实际结束，再检查请求取消及实例是否仍可用。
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

	// 3. 保持菜单操作串行，在状态锁外执行平台回调。
	safe := synchronizer.SyncCommands(ctx, convert.CommandMenuFromProto(request.Commands))
	return adapterResponse(&pb.AdapterCommandsSyncResponse{}, convert.ErrorToProto(safe))
}

// readNodes 核对转发所属账号后读取节点，并同时返回可编码的节点与平台错误。
func (r *adapterRuntime) readNodes(ctx context.Context, in *wire.Inbound) wire.Response {
	// 1. 核对读取权限并固定本次调用使用的实例。
	request := &pb.AdapterReadNodesRequest{}
	if err := decodeInvocation(in.Payload, request); err != nil {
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

	// 2. 用同一实例验证转发目标与载荷，避免重启后混用账号。
	target := request.Target
	if target.GetAdapterInstanceId() != request.InstanceId || target.GetAccountId() != instance.Account().ID || target.GetAdapterId() != r.descriptor.AdapterID || target.GetChatId() == "" {
		return dispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "node target does not match instance")
	}
	if err := validate.ReadNodes(request.Segment); err != nil {
		return dispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, err.Error())
	}

	// 3. 读取转发节点并编码回执，保留平台同时返回的部分错误。
	decoded := convert.ChainFromProto(&pb.MessageChain{Segments: []*pb.Segment{{Data: &pb.Segment_Forward{Forward: request.Segment}}}}, target)[0].(message.ForwardSegment)
	nodes, safe := reader.ReadNodes(ctx, convert.SessionFromProto(target), decoded)
	chain, err := convert.ChainToProto(message.Chain{message.ForwardSegment{Items: nodes}}, target)
	if err != nil {
		return dispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, err.Error())
	}
	return adapterResponse(&pb.ReadNodesResponse{Items: chain.Segments[0].GetForward().Items}, convert.ErrorToProto(safe))
}

// invokeAction 对已准入的实例执行平台动作，保留同时返回的 JSON 结果与安全错误。
func (r *adapterRuntime) invokeAction(ctx context.Context, in *wire.Inbound) wire.Response {
	request := &pb.AdapterActionRequest{}
	if err := decodeInvocation(in.Payload, request); err != nil {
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

// editMessage 在当前代次运行平台编辑，保留回执及平台错误。
func (r *adapterRuntime) editMessage(ctx context.Context, in *wire.Inbound) wire.Response {
	request := &pb.AdapterEditRequest{}
	if err := decodeInvocation(in.Payload, request); err != nil {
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
	// 平台请求在锁外执行，停止和其他实例的操作可继续推进。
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

// deleteMessages 在当前代次核对账号后撤回消息，保留回执及平台错误。
func (r *adapterRuntime) deleteMessages(ctx context.Context, in *wire.Inbound) wire.Response {
	request := &pb.AdapterDeleteRequest{}
	if err := decodeInvocation(in.Payload, request); err != nil {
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
	// 核对账号与执行撤回使用同一实例，避免同名实例重启后串用账号。
	if instance.Account().ID != request.Target.GetAccountId() {
		return dispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "target adapter or account does not match instance")
	}
	deleter, supported := instance.(adapter.Deleter)
	if !supported {
		return dispatchError(pb.ErrorCode_ERROR_CODE_UNSUPPORTED, "adapter instance does not support message deletion")
	}
	// 平台请求在锁外执行，停止和其他实例的操作可继续推进。
	result, safe := deleter.Delete(ctx, convert.SessionFromProto(request.Target), request.PlatformMessageIds)
	if result == nil {
		return wire.Response{Err: convert.ErrorToProto(safe)}
	}
	return adapterResponse(convert.DeleteResultToProto(result, request.Target), convert.ErrorToProto(safe))
}

// sendMessage 通过冻结的 Adapter 分发发送消息，保留回执及平台错误。
func (r *adapterRuntime) sendMessage(ctx context.Context, in *wire.Inbound) wire.Response {
	request := &pb.AdapterSendRequest{}
	if err := decodeInvocation(in.Payload, request); err != nil {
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
	encoded, err := convert.SendResultToProto(result, request.Target)
	if err != nil {
		return dispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, err.Error())
	}
	return adapterResponse(encoded, convert.ErrorToProto(safe))
}

// instanceCapabilities 复制生产 Session 的冻结能力；测试 fixture 使用独立显式能力及媒体接口。
func (r *adapterRuntime) instanceCapabilities(id string, instance adapter.Instance) []*pb.Capability {
	if r.fixture == nil {
		declared := r.protocolDescriptor.GetCapabilities()
		capabilities := make([]*pb.Capability, len(declared))
		for index, capability := range declared {
			capabilities[index] = proto.CloneOf(capability)
		}
		return capabilities
	}

	// 套件显式配置账号能力，独立的媒体读取仍由实例接口保证。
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

// call 在 Adapter Session 就绪且未停止时调用 Core 服务，并解码成功响应。
func (c *adapterCore) call(ctx context.Context, target string, request, response proto.Message) error {
	// 1. 通过 Adapter 门禁后编码并发送请求。
	a := c.runtime.activation
	if !a.ready.Load() || a.stopping.Load() {
		return &Error{Code: errcode.FailedPrecondition, Message: "adapter session is not active"}
	}

	payload, err := registry.EncodeProtoPayload(request)
	if err != nil {
		return err
	}
	result, err := c.runtime.session.Call(ctx, wire.Request{Target: target, Payload: payload})

	// 2. 优先返回 Core 的安全错误，调用成功才解码响应。
	if result.Err != nil {
		return &Error{Code: errcode.Code(validate.PublicCode(result.Err.GetCode())), Message: result.Err.GetSafeMessage()}
	}
	if err != nil {
		return err
	}
	return decodeInvocation(result.Payload, response)
}

// Deliver 向 Core 交付实例事件和可选游标，返回事件是否被接纳。停止后返回 FailedPrecondition。
func (c *adapterCore) Deliver(ctx context.Context, ev *message.Event, cursor []byte) (bool, error) {
	if c.stopped.Load() {
		return false, &Error{Code: errcode.FailedPrecondition, Message: "adapter instance has stopped"}
	}
	event, err := convert.EventToProto(ev)
	if err != nil {
		return false, err
	}
	response := &pb.AdapterDeliverResponse{}
	err = c.call(ctx, wire.ServiceCoreAdapterDeliver, &pb.AdapterDeliverRequest{InstanceId: c.instanceID, Event: event, Cursor: cursor}, response)
	return response.Accepted, err
}

// SaveCursor 为当前实例提交游标，不交付事件。停止后返回 FailedPrecondition。
func (c *adapterCore) SaveCursor(ctx context.Context, cursor []byte) error {
	if c.stopped.Load() {
		return &Error{Code: errcode.FailedPrecondition, Message: "adapter instance has stopped"}
	}
	return c.call(ctx, wire.ServiceCoreAdapterCursor, &pb.AdapterCursorRequest{InstanceId: c.instanceID, Cursor: cursor}, &pb.AdapterCursorResponse{})
}

// ReadMedia 读取 Core 媒体的一段数据，返回下一偏移及结束标记。停止后返回 FailedPrecondition。
func (c *adapterCore) ReadMedia(ctx context.Context, token string, offset uint64, length uint32) ([]byte, uint64, bool, error) {
	if c.stopped.Load() {
		return nil, 0, false, &Error{Code: errcode.FailedPrecondition, Message: "adapter instance has stopped"}
	}
	response := &pb.ReadResponse{}
	if err := c.call(ctx, wire.ServiceMediaRead, &pb.ReadRequest{Token: token, Offset: offset, Length: length}, response); err != nil {
		return nil, 0, false, err
	}
	return response.Data, response.NextOffset, response.Eof, nil
}

// ReportFailure 锁存实例的停止标记并报告安全错误，即使报告失败也保持交付关闭。
func (c *adapterCore) ReportFailure(ctx context.Context, safe *errcode.Error) error {
	c.stopped.Store(true)
	return c.call(ctx, wire.ServiceCoreAdapterStatus, &pb.AdapterStatusRequest{InstanceId: c.instanceID, State: pb.AdapterInstanceState_ADAPTER_INSTANCE_STATE_FAILED, SafeError: convert.ErrorToProto(safe)}, &pb.AdapterStatusResponse{})
}

// MediaURL 为当前实例申请可访问的媒体 URL，返回有效期。停止后返回 FailedPrecondition。
func (c *adapterCore) MediaURL(ctx context.Context, token, baseURL string) (string, time.Time, error) {
	if c.stopped.Load() {
		return "", time.Time{}, &Error{Code: errcode.FailedPrecondition, Message: "adapter instance has stopped"}
	}
	response := &pb.MediaURLResponse{}
	if err := c.call(ctx, wire.ServiceMediaURL, &pb.MediaURLRequest{Token: token, BaseUrl: baseURL}, response); err != nil {
		return "", time.Time{}, err
	}
	return response.Url, time.UnixMilli(response.ExpiresAtUnixMs), nil
}

// adapterSafeError 保留错误上下文，移除实例配置全文与其中的字符串值。
func adapterSafeError(err error, config []byte) string {
	safe := err.Error()
	if len(config) > 0 {
		safe = strings.ReplaceAll(safe, string(config), "[redacted]")
	}
	var value any
	if json.Unmarshal(config, &value) == nil {
		var redact func(any)
		redact = func(value any) {
			switch v := value.(type) {
			case string:
				if v != "" {
					safe = strings.ReplaceAll(safe, v, "[redacted]")
				}
			case map[string]any:
				for _, item := range v {
					redact(item)
				}
			case []any:
				for _, item := range v {
					redact(item)
				}
			}
		}
		redact(value)
	}
	return safe
}
