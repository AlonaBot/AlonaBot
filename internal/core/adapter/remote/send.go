package remote

import (
	"context"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
)

// Send 使用本实例的 Session 与代次发送消息，同时保留部分回执和远端错误。
func (entry *instance) Send(ctx context.Context, target *pb.Target, chain *pb.MessageChain) (*pb.SendResult, *pb.ErrorInfo) {
	return observeSend(ctx, wire.ServiceSend, target, func(ctx context.Context) (*pb.SendResult, *pb.ErrorInfo) {
		return entry.send(ctx, target, chain)
	})
}

// send 通过原 Session 和代次执行一次平台发送。
func (entry *instance) send(ctx context.Context, target *pb.Target, chain *pb.MessageChain) (*pb.SendResult, *pb.ErrorInfo) {
	// 1. 读取本实例的运行快照，状态锁只保护本地读取。
	p := entry.process
	p.mu.Lock()
	running := entry.running
	p.mu.Unlock()
	if !running {
		return nil, &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_UNAVAILABLE, SafeMessage: "adapter instance is unavailable"}
	}

	// 2. 请求携带固定代次，经原 Session 执行一次发送。
	request, err := payload(&pb.AdapterSendRequest{InstanceId: entry.id, InstanceGeneration: entry.generation, Target: target, Chain: chain})
	if err != nil {
		return nil, &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_INTERNAL, SafeMessage: err.Error()}
	}
	deadline, _ := ctx.Deadline() // 消息服务已固定请求期限，上传媒体可以超过默认请求期限。
	response, err := entry.session.Call(ctx, wire.Request{Target: wire.ServiceAdapterSend, Payload: request, Deadline: deadline})

	// 3. 先还原已完成的部分回执，再一起返回远端或传输错误。
	var result *pb.SendResult
	if response.Payload.SchemaID != "" {
		result = &pb.SendResult{}
		if err := decode(response.Payload, result); err != nil {
			return nil, &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_INTERNAL, SafeMessage: err.Error()}
		}
	}
	if response.Err != nil {
		return result, response.Err
	}
	if err != nil {
		return result, &pb.ErrorInfo{Code: wire.CodeOf(err), SafeMessage: err.Error()}
	}
	return result, nil
}
