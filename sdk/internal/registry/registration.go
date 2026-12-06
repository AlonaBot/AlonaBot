// Package registry 保存根 SDK 与分类子包共用的注册状态和调用边界。
//
// Scope 经私有嵌入只允许插件与子插件登记；状态归插件对象，按原登记顺序收集。
// 根包设置运行时入口，子包复用 Session 门禁、父调用和资源身份。
package registry

import (
	"context"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/componentresources"
	"github.com/AlonaBot/AlonaBot/internal/wire"
)

// Scope 关联一个插件或子插件与其共享注册器。
type Scope[S, B, T, E, C any, P interface{ Names() []string }] struct {
	ServiceScope[S, P]
	Tools         *[]ToolDeclaration
	Subscriptions *Subscriptions[B]
	Tasks         *Tasks[T]
	TaskContext   func(T) (*pb.Event, *wire.Inbound)
	Button        func(string, uint32) (any, func(func(string) (any, error), func(E, any) error), func(func(string) (any, error), func(C, any) error))
}

// State 通过私有嵌入提供封闭登记方法，作用域字段留在内部包。
type State[S, B, T, E, C any, P interface{ Names() []string }] struct{ scope Scope[S, B, T, E, C, P] }

// registrationScope 返回插件或子插件持有的登记作用域。
func (s *State[S, B, T, E, C, P]) registrationScope() *Scope[S, B, T, E, C, P] { return &s.scope }

// NewState 将已装配作用域交给插件对象持有。
func NewState[S, B, T, E, C any, P interface{ Names() []string }](scope Scope[S, B, T, E, C, P]) State[S, B, T, E, C, P] {
	return State[S, B, T, E, C, P]{scope: scope}
}

// Owner 封闭登记入口，由 sdk 的插件和子插件通过私有嵌入实现。
type Owner[S, B, T, E, C any, P interface{ Names() []string }] interface {
	registrationScope() *Scope[S, B, T, E, C, P]
}

// For 返回登记对象持有的作用域。
func For[S, B, T, E, C any, P interface{ Names() []string }](owner Owner[S, B, T, E, C, P]) *Scope[S, B, T, E, C, P] {
	return owner.registrationScope()
}

// ServiceScope 关联服务注册器和组件归属，也作为其他类别共享的资源入口。
type ServiceScope[C any, P interface{ Names() []string }] struct {
	Plugin   any
	Binding  *componentresources.Binding
	SubID    string
	Services *Services[C, P]
	Check    func()
}

// Entry 返回本次启动选定的组件入口。
func (s *ServiceScope[C, P]) Entry() string { return s.Binding.Entry }

// Resources 返回本次启动的只读构建资源。
func (s *ServiceScope[C, P]) Resources() componentresources.Resources { return s.Binding.Resources }

// Services 保存按登记顺序构建的服务和 Schema。
type Services[C any, P interface{ Names() []string }] struct {
	Services []Service[C]
	Builders []*ServiceBuilder[C, P]
	Schemas  map[string][]byte
	Errs     []error
}

// Service 保存冻结的服务描述和处理函数。
type Service[C any] struct {
	Plugin     any
	SubID      string
	Descriptor *pb.RouteDescriptor
	// Invoke 在用户 Handler 退出时调用 finish，再编码结果。
	Invoke func(ctx C, payload []byte, finish func()) ([]byte, error)
}

// ToolDeclaration 保存工具短名和收集时使用生成 Schema 冻结声明的入口。
type ToolDeclaration struct {
	Name    string
	Prepare func(map[string][]byte) (Tool, error)
}

// Tool 保存冻结的工具路由、子插件配置作用域及类型擦除的调用入口。
type Tool struct {
	SubID      string
	Descriptor *pb.RouteDescriptor
	// Invoke 接收根 SDK 构造的 *ToolContext；用户回调退出时调用 finish，再编码输出。
	Invoke func(ctx context.Context, arguments []byte, finish func()) ([]byte, error)
}

// Access 保留服务访问规则的内部枚举。
type Access int

const (
	AccessPrivate   Access = iota // 仅允许所属插件调用。
	AccessAllowlist               // 允许所属插件及明确准入的调用者。
	AccessPublic                  // 允许任意通过协议准入的插件调用。
)

// ServiceBuilder 保存收集前可修改的服务声明。
type ServiceBuilder[C any, P interface{ Names() []string }] struct {
	Scope              *ServiceScope[C, P]
	Name, Target       string
	Encoding           pb.PayloadEncoding
	Access             Access
	Allowlist          []string
	Reentrant          bool
	Optional           bool
	Priority           int32
	DeltaSchemaID      string
	DeltaSchemaVersion uint32
	Permission         P
	Handles            int
	AfterHandle        bool
	Prepare            func() (Service[C], error)
}

// Route 固定服务的 Schema、权限和访问规则，保留 Handler 的有效期边界。
func (b *ServiceBuilder[C, P]) Route(inputID, outputID string, inputVersion, outputVersion uint32, invoke func(C, []byte, func()) ([]byte, error)) Service[C] {
	access := pb.ServiceAccess_SERVICE_ACCESS_UNSPECIFIED
	switch b.Access {
	case AccessPrivate:
		access = pb.ServiceAccess_SERVICE_ACCESS_PRIVATE
	case AccessAllowlist:
		access = pb.ServiceAccess_SERVICE_ACCESS_ALLOWLIST
	case AccessPublic:
		access = pb.ServiceAccess_SERVICE_ACCESS_PUBLIC
	}
	return Service[C]{Plugin: b.Scope.Plugin, SubID: b.Scope.SubID, Descriptor: &pb.RouteDescriptor{
		RouteId: "svc." + b.Name, Kind: pb.RouteKind_ROUTE_KIND_SERVICE, DefaultEnabled: true,
		Priority: b.Priority, RequiredPermissions: b.Permission.Names(),
		InputSchemaId: inputID, InputSchemaVersion: inputVersion, OutputSchemaId: outputID, OutputSchemaVersion: outputVersion,
		Spec: &pb.RouteDescriptor_Service{Service: &pb.ServiceSpec{ServiceName: b.Name, Access: access, AllowlistPluginIds: b.Allowlist, Encoding: b.Encoding, Reentrant: b.Reentrant, Optional: b.Optional, DeltaSchemaId: b.DeltaSchemaID, DeltaSchemaVersion: b.DeltaSchemaVersion}},
	}, Invoke: invoke}
}

// Subscriptions 保存订阅构建链与冻结的回调。
type Subscriptions[C any] struct {
	Pending       []func() error
	Subscriptions []Subscription[C]
	Errs          []error
}

// Subscription 保存订阅描述及无用户权限的回调。
type Subscription[C any] struct {
	Plugin     any
	SubID      string
	Descriptor *pb.RouteDescriptor
	Invoke     func(C, []byte) error
}

// Tasks 保存按登记顺序完成的任务构建链。
type Tasks[C any] struct{ Pending []func() (Task[C], error) }

// Task 保存任务名、子插件归属及冻结的处理函数。
type Task[C any] struct {
	Name, SubID string
	Invoke      func(C) error
}

// Descriptor 返回任务的固定路由描述。
func (t Task[C]) Descriptor() *pb.RouteDescriptor {
	return &pb.RouteDescriptor{RouteId: "task." + t.Name, Kind: pb.RouteKind_ROUTE_KIND_TASK, DefaultEnabled: true, Spec: &pb.RouteDescriptor_Task{Task: &pb.TaskSpec{Name: t.Name}}}
}
