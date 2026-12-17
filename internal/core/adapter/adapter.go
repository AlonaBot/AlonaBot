// Package adapter 定义 Core 接纳事件、发送消息与查找平台实例的接口。
//
// [Instance] 负责平台接入，[Sink] 只接纳事件，[Registry] 按实例 ID 保存接入。
// [MessageDescriber] 提供出站声明，[MessageChecker] 提供可选的只读预检。
// 发送结果与错误可以同时存在，调用方须保留二者。
package adapter

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"sync"

	"github.com/AlonaBot/AlonaBot/contracts/message"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"google.golang.org/protobuf/proto"
)

// ErrQueueFull 表示 Core 的事件接纳队列已满。
var ErrQueueFull = errors.New("core event queue is full")

// ErrClosed 表示 Core 停机中，已停止接纳事件。
var ErrClosed = errors.New("event router is closed")

// Sink 接纳事件而不等待 Handler；队列已满时返回 ErrQueueFull，停机后返回 ErrClosed。
type Sink interface {
	Deliver(ctx context.Context, ev *pb.Event) error
}

// Instance 提供一个平台账号实例的接收与发送入口。
type Instance interface {
	AdapterID() string
	InstanceID() string
	AccountID() string
	Capabilities() []*pb.Capability
	// Start 完成凭证和冲突检查，启动接收后返回。
	Start(ctx context.Context, sink Sink) error
	Stop(ctx context.Context) error
	// Send 保留已确认结果，即使同时返回错误。
	Send(ctx context.Context, target *pb.Target, chain *pb.MessageChain) (*pb.SendResult, *pb.ErrorInfo)
}

// Registry 并发安全地保存 Adapter 实例及 Core 进程内的登记代次；使用 NewRegistry 创建。
// 实例 ID 允许在停用后复用，登记代次不复用，因此发现得到的旧目录不会绑定到后来启用的账号。
type Registry struct {
	Archive interface {
		Receive(context.Context, *pb.Event)
		Sent(context.Context, *pb.Target, *pb.MessageChain, *pb.SendResult, string, string)
		Delete(context.Context, *pb.Target, []string)
	} // 装配时可选绑定，实例运行期间只读。
	mu        sync.RWMutex      // 保护登记、代次和缺省选择，只在锁内访问本地状态。
	epochs    map[string]uint64 // 仅保存当前仍登记的实例代次。
	nextEpoch uint64            // 在同一次 Core 生命周期内不复用旧登记号。
	instances map[string]Instance
	defaults  map[string]string
}

// NewRegistry 创建空的实例注册表。
func NewRegistry() *Registry {
	return &Registry{instances: make(map[string]Instance), epochs: make(map[string]uint64)}
}

// Add 注册 in 并分配新的登记代次。实例已登记时返回错误，保留原实例和代次。
func (r *Registry) Add(in Instance) error {
	id := in.InstanceID()
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.instances[id]; ok {
		return fmt.Errorf("adapter instance %q already registered", id)
	}
	r.instances[id] = in
	r.nextEpoch++
	r.epochs[id] = r.nextEpoch
	return nil
}

// Get 查找实例 ID 对应的接入。
func (r *Registry) Get(instanceID string) (Instance, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	in, ok := r.instances[instanceID]
	return in, ok
}

// SetDefaults 复制并整体替换各 Adapter 的缺省实例，可与其他方法并发调用。
func (r *Registry) SetDefaults(defaults map[string]string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.defaults = maps.Clone(defaults)
}

// Complete 核对类型化会话并从显式实例补齐平台和账号，保留调用方填写的字段供准入检查。
func (r *Registry) Complete(target *pb.Target) (*pb.Target, *pb.ErrorInfo) {
	if _, _, _, _, err := message.ParseSID(message.SessionFromProto(target)); err != nil {
		return nil, &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, SafeMessage: err.Error()}
	}
	completed := proto.CloneOf(target)
	instance, ok := r.Get(completed.AdapterInstanceId)
	if !ok {
		return completed, nil
	}
	if completed.AdapterId == "" {
		completed.AdapterId = instance.AdapterID()
	}
	if completed.AccountId == "" {
		completed.AccountId = instance.AccountID()
	}
	return completed, nil
}

// Remove 撤销实例登记；不存在的 ID 无副作用，可与 Add、Get 并发调用。
func (r *Registry) Remove(instanceID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.instances, instanceID)
	delete(r.epochs, instanceID)
}

// ForwardNode 保留已校验、已登记的转发节点及其在本次平台响应中的位置。
type ForwardNode struct {
	OriginalIndex int // 平台原始列表的零基下标，后续过滤与授权均沿用此值。
	Content       *pb.ForwardItem
}

// NodesReader 查询当前目标内的完整递归节点，保留原始下标、有效结果与错误。
type NodesReader interface {
	ReadNodes(context.Context, *pb.Target, *pb.ForwardSegment) ([]ForwardNode, *pb.ErrorInfo)
}
