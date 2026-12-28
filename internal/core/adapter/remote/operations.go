package remote

import (
	"context"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
)

// Operations 向当前 Session 查询这个实例实际支持哪些操作。
// 查询结束时，如果原实例已经被替换，就丢弃响应。
func (i *instance) Operations(ctx context.Context) (*pb.AdapterOperationsResponse, error) {
	// 1. 只有原实例仍在当前 Session 上运行，才查询它的能力。
	p := i.process
	p.mu.Lock()
	running := i.running && p.session != nil && p.session.Session == i.session && p.instances[i.id] == i
	p.mu.Unlock()
	if !running {
		return nil, failure(pb.ErrorCode_ERROR_CODE_UNAVAILABLE, "adapter instance is unavailable")
	}

	// 2. 用启动代次把查询限定在这一次运行。
	// 等待 Adapter 时不持锁，否则停止和重连也得等查询结束。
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

	// 3. 查询期间可能已重连。仅在原实例仍在线时，把响应交给发现流程。
	p.mu.Lock()
	running = i.running && p.session != nil && p.session.Session == i.session && p.instances[i.id] == i
	p.mu.Unlock()
	if !running {
		return nil, failure(pb.ErrorCode_ERROR_CODE_UNAVAILABLE, "adapter instance changed during operation discovery")
	}
	return out, nil
}

// Inject 让管理端提交一条事件，沿用正常的入站校验。
// 这条事件可以更新会话记录，但不会登记平台媒体或更新游标。
// 如果没能入队，返回 RESOURCE_EXHAUSTED。
func (i *instance) Inject(ctx context.Context, event *pb.Event) error {
	// 1. 在锁内取得原实例的调用身份，给入站服务用来识别这次注入。
	// 原实例已停止或被替换，就不会提交事件。
	p := i.process
	p.mu.Lock()
	valid := i.running && p.session != nil && p.session.Session == i.session && p.instances[i.id] == i
	caller := p.caller
	p.mu.Unlock()
	if !valid {
		return failure(pb.ErrorCode_ERROR_CODE_UNAVAILABLE, "adapter instance is unavailable")
	}

	// 2. 把事件和原实例的启动代次交给正常入站流程。
	// 由它重新核对实例，防止重启后同一个 ID 接收了旧事件。
	request, err := payload(&pb.AdapterDeliverRequest{InstanceId: i.id, InstanceGeneration: i.generation, Events: []*pb.Event{event}})
	if err != nil {
		return err
	}
	response := p.serviceRequest(ctx, caller, &wire.Inbound{Target: wire.ServiceCoreAdapterDeliver, Payload: request}, i)
	if response.Err != nil {
		return &wire.CallError{ErrorInfo: response.Err}
	}

	// 3. 向管理端报告入队结果，而不是数据库提交结果。
	// 队列没接收时返回错误，但已经保存的会话记录仍然保留。
	accepted := &pb.AdapterDeliverResponse{}
	if err := decode(response.Payload, accepted); err != nil {
		return err
	}
	if !accepted.Admissions[0] {
		return failure(pb.ErrorCode_ERROR_CODE_RESOURCE_EXHAUSTED, "event dispatch queue is full")
	}
	return nil
}
