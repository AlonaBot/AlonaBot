package remote

import (
	"context"
	"errors"
	"sync"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/adapter"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
)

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

// Definitions 返回本实例所属 Session 的不可变定义。
func (i *instance) Definitions() *adapter.Definitions { return i.definitions }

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
	if entry.reconnecting != nil {
		entry.logAccount("started and is waiting for a connection", ev)
	} else {
		entry.logAccount("started", ev)
	}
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
			p.stopCommandSync(entry)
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
	p.stopCommandSync(entry)
	p.mu.Lock()
	ev := p.event(entry, "bot.offline")
	ev.EventPayload = &pb.EventPayload{Kind: &pb.EventPayload_BotOffline{BotOffline: &pb.BotOfflinePayload{AdapterId: p.opt.AdapterID, AdapterInstanceId: entry.id, AccountId: entry.account, Reason: reason, SafeError: safe}}}
	err := p.deliver(ctx, entry, ev, false)
	if errors.Is(err, adapter.ErrQueueFull) || errors.Is(err, adapter.ErrClosed) {
		return nil
	}
	return err
}
