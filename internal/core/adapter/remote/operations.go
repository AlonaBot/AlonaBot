package remote

import (
	"context"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/wire"
)

// Operations 从实例所属 Session 查询当前支持的动作，不将冻结声明视为在线能力。
// 请求携带实例启动代次，响应返回后再核对原实例仍绑定同一 Session。
func (i *instance) Operations(ctx context.Context) (*pb.AdapterOperationsResponse, error) {
	p := i.process
	p.mu.Lock()
	running := i.running && p.session != nil && p.session.Session == i.session && p.instances[i.id] == i
	p.mu.Unlock()
	if !running {
		return nil, failure(pb.ErrorCode_ERROR_CODE_UNAVAILABLE, "adapter instance is unavailable")
	}
	out := &pb.AdapterOperationsResponse{}
	request, err := payload(&pb.AdapterOperationsRequest{InstanceId: i.id, InstanceGeneration: i.generation})
	if err != nil {
		return nil, err
	}
	// Session 调用不占 Process 锁，停止或重连可正常推进；返回前会复核实例归属。
	response, err := i.session.Call(ctx, wire.Request{Target: wire.ServiceAdapterOperations, Payload: request})
	if err != nil {
		return nil, err
	}
	if err := decode(response.Payload, out); err != nil {
		return nil, err
	}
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
	p := i.process
	p.mu.Lock()
	valid := i.running && p.session != nil && p.session.Session == i.session && p.instances[i.id] == i
	caller := p.caller
	p.mu.Unlock()
	if !valid {
		return failure(pb.ErrorCode_ERROR_CODE_UNAVAILABLE, "adapter instance is unavailable")
	}
	// 同时绑定启动代次和具体实例，防止检查结束后被同名重启的实例接收。
	request, err := payload(&pb.AdapterDeliverRequest{InstanceId: i.id, InstanceGeneration: i.generation, Events: []*pb.Event{event}})
	if err != nil {
		return err
	}
	response := p.serviceRequest(ctx, caller, &wire.Inbound{Target: wire.ServiceCoreAdapterDeliver, Payload: request}, i)
	if response.Err != nil {
		return &wire.CallError{ErrorInfo: response.Err}
	}
	accepted := &pb.AdapterDeliverResponse{}
	if err := decode(response.Payload, accepted); err != nil {
		return err
	}
	if !accepted.Admissions[0] {
		return failure(pb.ErrorCode_ERROR_CODE_RESOURCE_EXHAUSTED, "event dispatch queue is full")
	}
	return nil
}
