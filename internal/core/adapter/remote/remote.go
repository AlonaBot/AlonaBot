// Package remote 将独立 Adapter 进程中的账号包装为 Core 的 adapter.Instance。
//
// [Process] 用 Bind 更换 Session、恢复已启用实例，用 Unbind 撤销运行登记。
// 启停串行执行，启动时连不上平台的实例在后台重试，入站交付独立处理；平台请求期间释放状态锁，允许同步回调 Core。
package remote

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/adapter"
	"github.com/AlonaBot/AlonaBot/internal/core/host"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/core/state/chat"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"google.golang.org/protobuf/proto"
)

const (
	schemaVersion = 1
	eventIDBytes  = 16
)

// Sink 接纳远程事件，并按实例的运行身份启停菜单同步。
type Sink interface {
	adapter.Sink
	StartCommandSync(adapter.Instance)
	StopCommandSync(adapter.Instance)
}

// Options 绑定一个安装包的进程身份、状态库与事件接纳入口。
type Options struct {
	AdapterID           string // 平台类型
	PluginID            string // Adapter 包的安装 ID，用于核对调用者与写游标
	Store               *chat.Store
	Registry            *adapter.Registry
	Sink                Sink
	RegisterIncoming    func(source adapter.Instance, media *pb.IncomingMedia) string // 装配处必须提供媒体 Store 的入站登记入口。
	FixtureCapabilities bool                                                          // 测试套件提供每个账号的完整能力集合。
}

// Process 并发安全地管理一个 Adapter 包进程及其账号实例。
type Process struct {
	opt          Options
	operations   sync.Mutex // 串行化 Bind、Unbind 与实例启停
	mu           sync.Mutex // 保护 session、instances 与实例状态；RPC 期间释放
	session      *host.Instance
	caller       router.Caller // 与当前 Session 的 Mux.For 使用相同身份，由 mu 保护
	instances    map[string]*instance
	failures     map[string]string // 最近失败的 safe_message，成功启动、停止或忘记实例时清除；mu 保护。
	declarations declarations      // 当前绑定 Session 的声明缓存，由 mu 保护

	nextGeneration uint64 // 由 mu 保护；每次启动尝试独占一代。
}

// instance 保存远端账号身份与启停状态；可变字段统一由 Process.mu 保护。
type instance struct {
	definitions  *adapter.Definitions // 创建实例时冻结，生命周期内只读。
	syncMu       sync.Mutex           // 串行化本次运行的菜单启停通知；不与 Process.mu 同时等待。
	needsStop    bool                 // SDK 中仍有待回收的平台实例
	process      *Process
	id           string
	generation   uint64           // 本次运行在所属 Session 内的身份。
	registered   adapter.Instance // 与 Registry 发布的实例相同，入站对象绑定此运行身份。
	config       []byte           // 只保留在内存中，恢复时重新下发
	enabled      bool             // 管理员要求运行，Bind 时恢复
	running      bool             // 已登记到 Registry，绑定当前 Session
	reconnecting *pb.ErrorInfo    // 平台连接中断或启动时连不上平台的原因；连接正常时为 nil。
	retry        *startRetry      // 启动时连不上平台，正在后台重试；其余情况为 nil。
	account      string
	displayName  *string
	username     string
	capabilities []*pb.Capability
	commandMenu  *pb.CommandMenuConfig // 启动响应的只读模式快照。
	dropped      uint64                // 事件队列满时累计丢弃数
	session      *wire.Session         // 本次运行所属 Session，旧 Registry 引用不得切到新 Session
	sessionKey   string                // 实例创建时绑定，Session 更换后旧实例仍保留旧值
}

// New 创建尚未绑定 Session 的 Adapter 包进程管理器。
func New(opt Options) *Process {
	return &Process{opt: opt, instances: make(map[string]*instance), failures: make(map[string]string)}
}

// Bind 绑定已激活的新 Session，并按保存的配置恢复全部已启用实例。
// caller 必须与为该 Session 装配 Mux.For 时使用的身份相同。
func (p *Process) Bind(ctx context.Context, in *host.Instance, caller router.Caller) error {
	// 1. 串行化实例操作并编译新 Session 的声明；编译失败时保留原绑定。
	p.operations.Lock()
	defer p.operations.Unlock()
	declarations, err := compileDeclarations(in.Adapter)
	if err != nil {
		return err
	}

	// 2. 解绑旧 Session 后发布新身份与声明，并记录需要恢复的启用实例。
	p.mu.Lock()
	previous := p.session
	p.mu.Unlock()
	if previous != nil && previous != in {
		p.unbind()
	}

	p.mu.Lock()
	p.session = in
	p.caller = caller
	p.declarations = declarations
	var enabled []*instance
	for _, entry := range p.instances {
		if entry.enabled {
			enabled = append(enabled, entry)
		}
	}
	p.mu.Unlock()

	if previous != in {
		go p.watchSession(in)
	}

	// 3. 用新绑定启动所有已启用实例，汇总各实例的启动失败。
	var errs []error
	for _, entry := range enabled {
		errs = append(errs, p.start(ctx, entry.id, entry.config))
	}
	return errors.Join(errs...)
}

// Unbind 在进程退出后撤销运行登记，保持启用状态供下次 Bind 恢复。
func (p *Process) Unbind() {
	p.operations.Lock()
	defer p.operations.Unlock()
	p.unbind()
}

// watchSession 只撤销自己仍持有的绑定；迟到的旧 Session 退出保留新实例。
func (p *Process) watchSession(in *host.Instance) {
	<-in.Session.Done()
	p.operations.Lock()
	defer p.operations.Unlock()
	p.mu.Lock()
	current := p.session == in
	p.mu.Unlock()
	if current {
		p.unbind()
	}
}

// unbind 清除绑定 Session 和声明，并把在线实例切为离线。调用方持有 operations 锁，实例的启用选择与配置保留。
func (p *Process) unbind() {
	p.stopRetries()
	p.mu.Lock()
	defer p.mu.Unlock()
	p.session = nil
	p.declarations = declarations{}
	for _, entry := range p.instances {
		if entry.running {
			if err := p.offline(context.Background(), entry, pb.BotOfflineReason_BOT_OFFLINE_REASON_ADAPTER_EXITED, nil); err != nil {
				slog.Error(fmt.Sprintf("Failed to deliver the offline event for instance %s of component %s: %v", entry.id, p.opt.PluginID, err), "plugin_id", p.opt.PluginID, "instance_id", entry.id, "error", err)
			}
		}
	}
}

// StartInstance 启动实例并登记账号归属；成功后交付 bot.online。
// 连不上平台时返回 nil，实例处于正在重连的状态，由后台继续启动。
func (p *Process) StartInstance(ctx context.Context, instanceID string, configJSON []byte) error {
	p.operations.Lock()
	defer p.operations.Unlock()
	return p.start(ctx, instanceID, configJSON)
}

// start 启动实例，取代它正在进行的后台重试。连不上平台时转入后台重试，其余失败保存安全摘要。
// 调用方持有 operations 锁。
func (p *Process) start(ctx context.Context, id string, config []byte) error {
	p.stopRetry(id)
	err := p.attempt(ctx, id, config)
	if reason := unreachable(err); reason != nil {
		p.retryStart(id, config, reason)
		return nil
	}
	if err != nil {
		p.recordStartFailure(id, err)
	}
	return err
}

// recordStartFailure 为未运行的实例保存启动失败的安全摘要。
func (p *Process) recordStartFailure(id string, err error) {
	// 协议错误已提供安全消息；存储或解码错误的完整文本仅由原调用方接收。
	message := "adapter instance start failed"
	var callErr *wire.CallError
	if errors.As(err, &callErr) {
		message = callErr.ErrorInfo.GetSafeMessage()
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if entry := p.instances[id]; entry == nil || !entry.running {
		p.failures[id] = message
	}
}

// attempt 启动一次实例，校验并登记账号和能力。
// 调用方持有 operations 锁，或是该实例唯一的后台重试。
func (p *Process) attempt(ctx context.Context, id string, config []byte) error {
	// 1. 核对本地运行状态并读取 Core 持久化的游标。
	p.mu.Lock()
	bound := p.session
	if entry := p.instances[id]; entry != nil && entry.running {
		p.mu.Unlock()
		return failure(pb.ErrorCode_ERROR_CODE_ALREADY_EXISTS, "adapter instance already running")
	}
	previous := p.instances[id]
	cleanup := previous != nil && previous.needsStop && bound != nil && previous.session == bound.Session
	p.mu.Unlock()
	if bound == nil {
		return failure(pb.ErrorCode_ERROR_CODE_UNAVAILABLE, "adapter session is unavailable")
	}
	if cleanup {
		if err := call(ctx, bound.Session, wire.ServiceAdapterInstanceStop, &pb.AdapterInstanceStopRequest{InstanceId: id}, &pb.AdapterInstanceStopResponse{}); err != nil {
			return err
		}
		p.mu.Lock()
		previous.needsStop = false
		p.mu.Unlock()
	}
	cursor, err := p.opt.Store.AdapterCursor(ctx, id)
	if err != nil {
		return err
	}
	response := &pb.AdapterInstanceStartResponse{}
	p.mu.Lock()
	p.nextGeneration++
	generation := p.nextGeneration
	p.mu.Unlock()
	err = call(ctx, bound.Session, wire.ServiceAdapterInstanceStart, &pb.AdapterInstanceStartRequest{InstanceId: id, ConfigJson: string(config), Cursor: cursor, InstanceGeneration: generation}, response)
	if err != nil {
		return err
	}

	// 2. 实例能力与账号均在发布前校验，失败时停止刚启动的实例。
	// 其他实例可能同时在后台启动，账号查重与登记必须在同一段状态锁内完成。
	if err := validate.Capabilities(response.Capabilities); err != nil {
		stopErr := call(ctx, bound.Session, wire.ServiceAdapterInstanceStop, &pb.AdapterInstanceStopRequest{InstanceId: id}, &pb.AdapterInstanceStopResponse{})
		return errors.Join(err, stopErr)
	}
	p.mu.Lock()
	var conflict bool
	for _, entry := range p.instances {
		if entry.running && entry.account == response.AccountId {
			conflict = true
		}
	}
	if response.AccountId == "" || conflict {
		p.mu.Unlock()
		stopErr := call(ctx, bound.Session, wire.ServiceAdapterInstanceStop, &pb.AdapterInstanceStopRequest{InstanceId: id}, &pb.AdapterInstanceStopResponse{})
		code := pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT
		message := "adapter returned an empty account_id"
		if conflict {
			code = pb.ErrorCode_ERROR_CODE_ALREADY_EXISTS
			message = "adapter account already running"
		}
		return errors.Join(failure(code, message), stopErr)
	}

	// 3. 运行登记与在线事件在状态锁内完成，服务只接纳已登记实例。
	entry := &instance{definitions: p.declarations.resources, needsStop: true, process: p, id: id, generation: generation, config: append([]byte(nil), config...), enabled: true, running: true, reconnecting: response.ConnectionError, account: response.AccountId, displayName: response.AccountDisplayName, username: response.GetAccountUsername(), capabilities: response.Capabilities, commandMenu: response.CommandMenu, session: bound.Session}
	entry.sessionKey = p.caller.SessionKey
	var registered adapter.Instance = entry
	for _, capability := range entry.capabilities {
		if capability.GetName() == mediaReadCapability && capability.GetVersion() == 1 && capability.GetSupported() {
			registered = &mediaInstance{instance: entry}
			break
		}
	}
	entry.registered = registered
	if err := p.opt.Registry.Add(registered); err != nil {
		p.mu.Unlock()
		stopErr := call(ctx, bound.Session, wire.ServiceAdapterInstanceStop, &pb.AdapterInstanceStopRequest{InstanceId: id}, &pb.AdapterInstanceStopResponse{})
		return errors.Join(err, stopErr)
	}
	p.instances[id] = entry
	delete(p.failures, id)
	ev := p.event(entry, "bot.online")
	ev.EventPayload = &pb.EventPayload{Kind: &pb.EventPayload_BotOnline{BotOnline: &pb.BotOnlinePayload{AdapterId: p.opt.AdapterID, AdapterInstanceId: id, AccountId: entry.account, AccountDisplayName: entry.displayName}}}
	err = p.deliver(ctx, entry, ev, false)
	p.mu.Unlock()
	p.startCommandSync(entry)
	if errors.Is(err, adapter.ErrQueueFull) {
		return nil
	}
	return err
}

// StopInstance 停用单个实例；实例保留为未启用，下次 Bind 跳过它。
func (p *Process) StopInstance(ctx context.Context, instanceID string) error {
	// 1. 串行化实例操作，在锁内确认停止请求应交给哪个已绑定的 Session。
	p.operations.Lock()
	defer p.operations.Unlock()
	p.stopRetry(instanceID)
	p.mu.Lock()
	entry, ok := p.instances[instanceID]
	bound := p.session
	cleanup := ok && entry.needsStop && bound != nil && entry.session == bound.Session
	_, failed := p.failures[instanceID]
	if !ok && failed {
		// 从未启动成功的实例只有失败记录，清除后即为停用。
		delete(p.failures, instanceID)
		p.mu.Unlock()
		return nil
	}
	p.mu.Unlock()
	if !ok {
		return failure(pb.ErrorCode_ERROR_CODE_NOT_FOUND, "adapter instance not found")
	}

	// 2. 对当前 Session 的实例执行停止。
	var stopErr error
	if cleanup {
		// 先取消菜单回调，再等待 SDK 排空；反向顺序会让 stop 等待仍在途的菜单。
		// 从未连上平台的实例没有登记，也就没有菜单回调。
		if entry.registered != nil {
			entry.syncMu.Lock()
			p.opt.Sink.StopCommandSync(entry.registered)
			entry.syncMu.Unlock()
		}
		stopErr = call(ctx, bound.Session, wire.ServiceAdapterInstanceStop, &pb.AdapterInstanceStopRequest{InstanceId: instanceID}, &pb.AdapterInstanceStopResponse{})
	}

	// 3. 记录停用意图并发布离线；停止失败时保留待清理状态。
	p.mu.Lock()
	defer p.mu.Unlock()
	entry.enabled = false
	if stopErr == nil {
		delete(p.failures, instanceID)
	}
	if cleanup && stopErr == nil {
		entry.needsStop = false
	}

	if entry.running {
		return errors.Join(stopErr, p.offline(ctx, entry, pb.BotOfflineReason_BOT_OFFLINE_REASON_STOPPED, nil))
	}
	return stopErr
}

// offline 清除 running 并撤销注册，实例故障时保存安全错误。enabled 和 needsStop 由调用方管理。
// 调用方持有状态锁，停止菜单同步期间暂时释放。交付离线事件失败时仍保持离线。
// 整机停机先停止接纳事件再停组件，此时不再交付离线事件。
func (p *Process) offline(ctx context.Context, entry *instance, reason pb.BotOfflineReason, safe *pb.ErrorInfo) error {
	entry.running = false
	if reason == pb.BotOfflineReason_BOT_OFFLINE_REASON_INSTANCE_FAILED {
		p.failures[entry.id] = safe.GetSafeMessage()
	}
	p.opt.Registry.Remove(entry.id)
	// 回调可重新读取实例状态，必须释放 Process.mu；停止只携带本次运行身份。
	p.mu.Unlock()
	entry.syncMu.Lock()
	p.opt.Sink.StopCommandSync(entry.registered)
	entry.syncMu.Unlock()
	p.mu.Lock()
	ev := p.event(entry, "bot.offline")
	ev.EventPayload = &pb.EventPayload{Kind: &pb.EventPayload_BotOffline{BotOffline: &pb.BotOfflinePayload{AdapterId: p.opt.AdapterID, AdapterInstanceId: entry.id, AccountId: entry.account, Reason: reason, SafeError: safe}}}
	err := p.deliver(ctx, entry, ev, false)
	if errors.Is(err, adapter.ErrQueueFull) || errors.Is(err, adapter.ErrClosed) {
		return nil
	}
	return err
}

// event 用实例的可信身份生成带时间和唯一 ID 的 Adapter 事件。
func (p *Process) event(entry *instance, eventType string) *pb.Event {
	id := make([]byte, eventIDBytes)
	rand.Read(id)
	return &pb.Event{EventId: hex.EncodeToString(id), EventType: eventType, SourceKind: pb.EventSourceKind_EVENT_SOURCE_KIND_ADAPTER, OccurredAtUnixMs: time.Now().UnixMilli(), AdapterId: proto.String(p.opt.AdapterID), AdapterInstanceId: proto.String(entry.id), AccountId: proto.String(entry.account)}
}

// deliver 登记入站媒体并投递事件。只修改媒体的 Token，队列满时累加实例丢弃数并返回 ErrQueueFull。
// 调用方持有状态锁。
func (p *Process) deliver(ctx context.Context, entry *instance, ev *pb.Event, emit bool) error {
	seen := make(map[*pb.IncomingMedia]bool)
	if err := entry.definitions.WalkEvent(ev, adapter.ResourceVisitor{Media: func(source *pb.MediaSource) error {
		if incoming := source.GetIncomingRef(); incoming != nil && !seen[incoming] {
			seen[incoming] = true
			incoming.Token = p.opt.RegisterIncoming(entry.registered, incoming)
		}
		return nil
	}}); err != nil {
		return err
	}
	ctx = adapter.WithDefinitions(ctx, entry.definitions)
	if archive := p.opt.Registry.Archive; archive != nil {
		archive.Receive(ctx, ev)
	}
	// Emit 在入队后即返回，RPC 期限与后续分发无关。已取消的请求仍由 Router 拒绝并计数。
	if emit && ctx.Err() == nil {
		ctx = context.WithoutCancel(ctx)
	}
	err := p.opt.Sink.Deliver(ctx, ev)
	if errors.Is(err, adapter.ErrQueueFull) {
		entry.dropped++
		slog.Warn(fmt.Sprintf("Dropped an event from instance %s of component %s after %d total drops", entry.id, p.opt.PluginID, entry.dropped), "plugin_id", p.opt.PluginID, "instance_id", entry.id, "dropped", entry.dropped)
		return adapter.ErrQueueFull
	}
	return err
}

// AdapterID 返回创建本实例的 Adapter 标识。
func (entry *instance) AdapterID() string { return entry.process.opt.AdapterID }

// InstanceID 返回 Core 登记的实例标识。
func (entry *instance) InstanceID() string { return entry.id }

// AccountID 返回启动响应绑定的平台账号标识。
func (entry *instance) AccountID() string { return entry.account }

// AccountName 返回启动响应中的 account_username；平台没有用户名时返回空串。
func (entry *instance) AccountName() string {
	return entry.username
}

// Capabilities 返回本次实例启动时报告的能力。
func (entry *instance) Capabilities() []*pb.Capability { return entry.capabilities }

// Start 沿用保存的配置重启实例，事件统一经 Options.Sink 交付。
func (entry *instance) Start(ctx context.Context, _ adapter.Sink) error {
	return entry.process.StartInstance(ctx, entry.id, entry.config)
}

// Stop 停用本实例，并保留停用选择供下次绑定使用。
func (entry *instance) Stop(ctx context.Context) error {
	return entry.process.StopInstance(ctx, entry.id)
}

// Send 使用本实例的 Session 与代次发送消息，同时保留部分回执和远端错误。
func (entry *instance) Send(ctx context.Context, target *pb.Target, chain *pb.MessageChain) (*pb.SendResult, *pb.ErrorInfo) {
	return observeSend(ctx, wire.ServiceSend, target, func(ctx context.Context) (*pb.SendResult, *pb.ErrorInfo) {
		result, safe := entry.send(ctx, target, chain)
		if archive := entry.process.opt.Registry.Archive; archive != nil && result != nil {
			archive.Sent(ctx, target, chain, result, "", entry.AccountName())
		}
		return result, safe
	})
}

// send 通过原 Session 和代次执行一次平台发送。
func (entry *instance) send(ctx context.Context, target *pb.Target, chain *pb.MessageChain) (*pb.SendResult, *pb.ErrorInfo) {
	// 1. 读取本实例的运行快照，状态锁只保护本地读取。
	p := entry.process
	p.mu.Lock()
	running := entry.running
	p.mu.Unlock()
	if !running {
		return nil, &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_UNAVAILABLE, SafeMessage: "adapter instance is unavailable"}
	}

	// 2. 请求携带固定代次，经原 Session 执行一次发送。
	request, err := payload(&pb.AdapterSendRequest{InstanceId: entry.id, InstanceGeneration: entry.generation, Target: target, Chain: chain})
	if err != nil {
		return nil, &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_INTERNAL, SafeMessage: err.Error()}
	}
	deadline, _ := ctx.Deadline() // 消息服务已固定请求期限，上传媒体可以超过默认请求期限。
	response, err := entry.session.Call(ctx, wire.Request{Target: wire.ServiceAdapterSend, Payload: request, Deadline: deadline})

	// 3. 先还原已完成的部分回执，再一起返回远端或传输错误。
	var result *pb.SendResult
	if response.Payload.SchemaID != "" {
		result = &pb.SendResult{}
		if err := decode(response.Payload, result); err != nil {
			return nil, &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_INTERNAL, SafeMessage: err.Error()}
		}
	}
	if response.Err != nil {
		return result, response.Err
	}
	if err != nil {
		return result, &pb.ErrorInfo{Code: wire.CodeOf(err), SafeMessage: err.Error()}
	}
	return result, nil
}

// failure 构造保留协议错误码和安全消息的调用错误。
func failure(code pb.ErrorCode, message string) error {
	return &wire.CallError{ErrorInfo: &pb.ErrorInfo{Code: code, SafeMessage: message}}
}

// payload 编码带固定 Schema 版本的 Protobuf 载荷，保留编码错误。
func payload(message proto.Message) (wire.Payload, error) {
	encoded, err := proto.Marshal(message)
	return wire.Payload{Encoding: pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF, SchemaID: validate.SchemaID(message), SchemaVersion: schemaVersion, Bytes: encoded}, err
}

// decode 核对入站载荷的编码和 Schema，再将 Protobuf 写入 message。
func decode(in wire.Payload, message proto.Message) error {
	if in.Encoding != pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF || in.SchemaID != validate.SchemaID(message) || in.SchemaVersion != schemaVersion {
		return fmt.Errorf("expected %s protobuf schema version %d", message.ProtoReflect().Descriptor().Name(), schemaVersion)
	}
	return proto.Unmarshal(in.Bytes, message)
}

// call 在指定 Session 调用 Adapter 服务。有载荷时先解码到 response，解码成功后保留原调用错误。
func call(ctx context.Context, session *wire.Session, target string, request, response proto.Message) error {
	encoded, err := payload(request)
	if err != nil {
		return err
	}
	out, err := session.Call(ctx, wire.Request{Target: target, Payload: encoded})
	if out.Payload.SchemaID != "" {
		if decodeErr := decode(out.Payload, response); decodeErr != nil {
			return decodeErr
		}
	}
	return err
}

// Definitions 返回本实例所属 Session 的不可变定义。
func (i *instance) Definitions() *adapter.Definitions { return i.definitions }
