// Package remote 将独立 Adapter 进程中的账号包装为 Core 的 adapter.Instance。
//
// [Process] 用 Bind 更换 Session、恢复已启用实例，用 Unbind 撤销运行登记。
// 启停串行执行，启动时连不上平台的实例在后台重试，入站交付独立处理；平台请求期间释放状态锁，允许同步回调 Core。
package remote

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/adapter"
	"github.com/AlonaBot/AlonaBot/internal/core/component/session"
	"github.com/AlonaBot/AlonaBot/internal/core/host"
	"github.com/AlonaBot/AlonaBot/internal/core/state/chat"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
	"google.golang.org/protobuf/proto"
)

const schemaVersion = 1

// CommandMenus 按登记的实例身份同步菜单，迟到的停止通知只撤销对应的那次运行。
type CommandMenus interface {
	StartCommandSync(adapter.Instance)
	StopCommandSync(adapter.Instance)
}

// Options 绑定一个安装包的进程身份、状态库与事件接纳入口。
type Options struct {
	AdapterID           string // 平台类型
	PluginID            string // Adapter 包的安装 ID，用于核对调用者与写游标
	Store               *chat.Store
	Registry            *adapter.Registry
	Sink                adapter.Sink
	Menus               CommandMenus
	RegisterIncoming    func(source adapter.Instance, media *pb.IncomingMedia) string // 装配处必须提供媒体 Store 的入站登记入口。
	FixtureCapabilities bool                                                          // 测试套件提供每个账号的完整能力集合。
}

// Process 并发安全地管理一个 Adapter 包进程及其账号实例。
type Process struct {
	opt          Options
	operations   sync.Mutex // 串行化 Bind、Unbind 与实例启停
	mu           sync.Mutex // 保护 session、instances 与实例状态；RPC 期间释放
	session      *host.Instance
	caller       session.Identity // 与私有请求入口共用本次连接身份，由 mu 保护
	instances    map[string]*instance
	failures     map[string]string // 最近失败的 safe_message，成功启动、停止或忘记实例时清除；mu 保护。
	declarations declarations      // 当前绑定 Session 的声明缓存，由 mu 保护

	nextGeneration uint64 // 由 mu 保护；每次启动尝试独占一代。
}

// New 创建尚未绑定 Session 的 Adapter 包进程管理器。
func New(opt Options) *Process {
	return &Process{opt: opt, instances: make(map[string]*instance), failures: make(map[string]string)}
}

// Bind 绑定已激活的新 Session，并按保存的配置恢复全部已启用实例。
// caller 必须与该 Session 私有请求入口使用的身份相同。
func (p *Process) Bind(ctx context.Context, in *host.Instance, caller session.Identity) error {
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
