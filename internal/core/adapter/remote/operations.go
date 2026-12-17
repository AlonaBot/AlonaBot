package remote

import (
	"context"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/wire"
)

// Operations 向当前 Session 查询这个实例实际支持哪些操作。
// 查询结束时，如果原实例已经被替换，就丢弃响应。
func (i *instance) Operations(ctx context.Context) (*pb.AdapterOperationsResponse, error) {
	// 1. 检查原实例是否仍在运行，并且还使用同一个 Session。
	p := i.process
	p.mu.Lock()
	running := i.running && p.session != nil && p.session.Session == i.session && p.instances[i.id] == i
	p.mu.Unlock()
	if !running {
		return nil, failure(pb.ErrorCode_ERROR_CODE_UNAVAILABLE, "adapter instance is unavailable")
	}

	// 2. 带上原实例的启动代次向 Adapter 查询。
	// 等待响应时不持锁，让停止和重连可以继续。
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

	// 3. 收到响应后重新检查实例。如果等待期间换了实例，就返回错误。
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
	// 1. 检查原实例是否仍在用当前 Session，并记下这个 Session 的调用身份。
	p := i.process
	p.mu.Lock()
	valid := i.running && p.session != nil && p.session.Session == i.session && p.instances[i.id] == i
	caller := p.caller
	p.mu.Unlock()
	if !valid {
		return failure(pb.ErrorCode_ERROR_CODE_UNAVAILABLE, "adapter instance is unavailable")
	}

	// 2. 把事件连同原实例和启动代次交给入站服务。
	// 即使重启后用了同一个实例 ID，新实例也不会接收这条事件。
	request, err := payload(&pb.AdapterDeliverRequest{InstanceId: i.id, InstanceGeneration: i.generation, Events: []*pb.Event{event}})
	if err != nil {
		return err
	}
	response := p.serviceRequest(ctx, caller, &wire.Inbound{Target: wire.ServiceCoreAdapterDeliver, Payload: request}, i)
	if response.Err != nil {
		return &wire.CallError{ErrorInfo: response.Err}
	}

	// 3. 检查事件有没有入队。没入队时返回错误，但不撤回已保存的会话记录。
	accepted := &pb.AdapterDeliverResponse{}
	if err := decode(response.Payload, accepted); err != nil {
		return err
	}
	if !accepted.Admissions[0] {
		return failure(pb.ErrorCode_ERROR_CODE_RESOURCE_EXHAUSTED, "event dispatch queue is full")
	}
	return nil
}
