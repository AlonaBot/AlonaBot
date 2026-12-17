package adapter

import (
	"context"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
)

// OperationCatalog 查询运行实例的动作支持目录，结果随实例和 Session 更换失效。
// 目录描述运行能力，不检查调用者对目标会话的权限。
type OperationCatalog interface {
	Operations(context.Context) (*pb.AdapterOperationsResponse, error)
}

type instanceContextKey struct{}

// instanceBinding 同时记录注册表、实例 ID 和登记代次，避免不同注册表中的同名实例互相继承。
type instanceBinding struct {
	registry *Registry
	id       string
	epoch    uint64
}

// Pin 返回绑定 id 当前登记代次的新上下文及实例，不修改原 ctx。
// id 不在线或 ctx 在同一注册表中已绑定失效代次时返回 false，不重新绑定替代实例。
func (r *Registry) Pin(ctx context.Context, id string) (context.Context, Instance, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	instance, ok := r.instances[id]
	if !ok {
		return ctx, nil, false
	}
	// 嵌套目录查询沿用入口代次，避免替换后重新绑定到另一个实例。
	if binding, yes := ctx.Value(instanceContextKey{}).(instanceBinding); yes && binding.registry == r && binding.id == id && binding.epoch != r.epochs[id] {
		return ctx, nil, false
	}
	return context.WithValue(ctx, instanceContextKey{}, instanceBinding{r, id, r.epochs[id]}), instance, true
}

// PinnedEpoch 返回 Pin 保存在 ctx 中的登记号；未绑定时返回零，不重新解析实例。
// 登记号只在本次 Core 生命周期内区分实例，不证明调用者仍有访问权限。
func PinnedEpoch(ctx context.Context) uint64 {
	binding, _ := ctx.Value(instanceContextKey{}).(instanceBinding)
	return binding.epoch
}

// Resolve 查找 id；如果 ctx 已绑定同一注册表中的 id，则只返回该登记代次。
// 实例不存在或代次已替换时返回 false，不能把新实例交给持有旧目录的调用。
func (r *Registry) Resolve(ctx context.Context, id string) (Instance, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	instance, ok := r.instances[id]
	if binding, yes := ctx.Value(instanceContextKey{}).(instanceBinding); yes && binding.registry == r && binding.id == id && binding.epoch != r.epochs[id] {
		return nil, false
	}
	return instance, ok
}
