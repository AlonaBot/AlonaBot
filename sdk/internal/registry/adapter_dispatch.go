package registry

import (
	"context"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

// AdapterDispatch 保存冻结注册表的协议分发入口。私有方法只供 SDK 内部调用。
type AdapterDispatch[I any] struct {
	fixtureDeclarations func(any)
	supports            func(string) bool
	check               func(I, context.Context, *pb.Target, *pb.MessageChain) (message.SupportStatus, *errcode.Error)
	send                func(I, context.Context, *pb.Target, *pb.MessageChain) (*message.SendResult, *errcode.Error)
}

// NewAdapterDispatch 将协议分发绑定到同一个注册表快照。
func NewAdapterDispatch[I any](
	check func(I, context.Context, *pb.Target, *pb.MessageChain) (message.SupportStatus, *errcode.Error),
	send func(I, context.Context, *pb.Target, *pb.MessageChain) (*message.SendResult, *errcode.Error),
	supports func(string) bool,
	fixtureDeclarations func(any),
) AdapterDispatch[I] {
	return AdapterDispatch[I]{check: check, send: send, supports: supports, fixtureDeclarations: fixtureDeclarations}
}

// adapterDispatch 返回绑定快照的分发函数，供内部约束提取而保持公开入口类型化。
func (d AdapterDispatch[I]) adapterDispatch() AdapterDispatch[I] { return d }

// AdapterDispatchSource 由绑定注册表实现，供 SDK 内部提取协议分发函数。
type AdapterDispatchSource[I any] interface {
	adapterDispatch() AdapterDispatch[I]
}

// AdapterSupportsOperation 查询本 Session 从静态实例类型冻结的标准 RPC 资格。
func AdapterSupportsOperation[I any](source AdapterDispatchSource[I], rpc string) bool {
	return source.adapterDispatch().supports(rpc)
}

// CheckAdapterMessage 在原 Session 的冻结注册表内执行只读预检。
func CheckAdapterMessage[I any](source AdapterDispatchSource[I], instance I, ctx context.Context, target *pb.Target, chain *pb.MessageChain) (message.SupportStatus, *errcode.Error) {
	return source.adapterDispatch().check(instance, ctx, target, chain)
}

// SendAdapterMessage 在原 Session 的冻结注册表内执行发送。
func SendAdapterMessage[I any](source AdapterDispatchSource[I], instance I, ctx context.Context, target *pb.Target, chain *pb.MessageChain) (*message.SendResult, *errcode.Error) {
	return source.adapterDispatch().send(instance, ctx, target, chain)
}

// SetAdapterFixtureDeclarations 在同进程测试 Session 冻结前登记套件的静态格式和扩展声明。
func SetAdapterFixtureDeclarations[I any](source AdapterDispatchSource[I], declarations any) {
	source.adapterDispatch().fixtureDeclarations(declarations)
}
