package remote

import (
	"context"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/wire"
)

// Operations 从实例所属 Session 查询当前支持的动作，不将冻结声明视为在线能力。
// 请求携带实例启动代次，响应返回后再核对原实例仍绑定同一 Session。
func (i *instance) Operations(ctx context.Context) (*pb.AdapterOperationsResponse, error) {
	// 1. 确认当前绑定属于原实例与 Session；不同代次的能力不能共用。
	p := i.process
	p.mu.Lock()
	running := i.running && p.session != nil && p.session.Session == i.session && p.instances[i.id] == i
	p.mu.Unlock()
	if !running {
		return nil, failure(pb.ErrorCode_ERROR_CODE_UNAVAILABLE, "adapter instance is unavailable")
	}

	// 2. 带原启动代次向实例查询；发起 RPC 时不持锁，停止或重连仍能推进。
	out := &pb.AdapterOperationsResponse{}
	request, err := payload(&pb.AdapterOperationsRequest{InstanceId: i.id, InstanceGeneration: i.generation})
	if err != nil {
		return nil, err
	}
	response, err := i.session.Call(ctx, wire.Request{Target: wire.ServiceAdapterOperations, Payload: request})
	if err != nil {
		return nil, err
	}
	if err := decode(response.Payload, out); err != nil {
		return nil, err
	}

	// 3. 返回响应前复核原绑定，不把旧实例的响应交给接替实例。
	p.mu.Lock()
	running = i.running && p.session != nil && p.session.Session == i.session && p.instances[i.id] == i
	p.mu.Unlock()
	if !running {
		return nil, failure(pb.ErrorCode_ERROR_CODE_UNAVAILABLE, "adapter instance changed during operation discovery")
	}
	return out, nil
}

// Inject 将管理端注入的 event 作为单事件批次交给原实例的入站验证。
// 注入可以更新会话观察，但不登记平台媒体或推进接收游标；未入队时返回 RESOURCE_EXHAUSTED。
func (i *instance) Inject(ctx context.Context, event *pb.Event) error {
	// 1. 固定原实例与调用者；未绑定到当前 Session 时不接受注入。
	p := i.process
	p.mu.Lock()
	valid := i.running && p.session != nil && p.session.Session == i.session && p.instances[i.id] == i
	caller := p.caller
	p.mu.Unlock()
	if !valid {
		return failure(pb.ErrorCode_ERROR_CODE_UNAVAILABLE, "adapter instance is unavailable")
	}

	// 2. 交给正常入站服务，并用原实例及启动代次防住同名替换。
	request, err := payload(&pb.AdapterDeliverRequest{InstanceId: i.id, InstanceGeneration: i.generation, Events: []*pb.Event{event}})
	if err != nil {
		return err
	}
	response := p.serviceRequest(ctx, caller, &wire.Inbound{Target: wire.ServiceCoreAdapterDeliver, Payload: request}, i)
	if response.Err != nil {
		return &wire.CallError{ErrorInfo: response.Err}
	}

	// 3. 单独判断入队结果；队列满不代表已提交的会话观察被撤销。
	accepted := &pb.AdapterDeliverResponse{}
	if err := decode(response.Payload, accepted); err != nil {
		return err
	}
	if !accepted.Admissions[0] {
		return failure(pb.ErrorCode_ERROR_CODE_RESOURCE_EXHAUSTED, "event dispatch queue is full")
	}
	return nil
}
