package remote

import (
	"context"
	"fmt"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/adapter"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
	"google.golang.org/protobuf/proto"
)

// ReadNodes 查询绑定账号的节点，递归登记媒体后保留有效节点的原始下标及平台错误。
func (i *instance) ReadNodes(ctx context.Context, target *pb.Target, segment *pb.ForwardSegment) ([]adapter.ForwardNode, *pb.ErrorInfo) {
	// 1. 检查绑定账号仍在运行，再向固定的 Session 和实例代次查询节点。
	p := i.process
	p.mu.Lock()
	running := i.running
	p.mu.Unlock()
	if !running {
		return nil, &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_UNAVAILABLE, SafeMessage: "adapter instance is unavailable"}
	}

	request, err := payload(&pb.AdapterReadNodesRequest{InstanceId: i.id, InstanceGeneration: i.generation, Target: target, Segment: segment})
	if err != nil {
		return nil, &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_INTERNAL, SafeMessage: err.Error()}
	}
	response, callError := i.session.Call(ctx, wire.Request{Target: wire.ServiceAdapterReadNodes, Payload: request})

	// 2. 按冻结资源声明校验每个返回节点并登记媒体；坏节点只追加原始下标诊断。
	result := &pb.ReadNodesResponse{}
	var nodes []adapter.ForwardNode
	if response.Payload.SchemaID != "" {
		if err := decode(response.Payload, result); err != nil {
			return nil, &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_INTERNAL, SafeMessage: err.Error()}
		}

		nodes = make([]adapter.ForwardNode, 0, len(result.Items))
		for index, item := range result.Items {
			var validation error
			if item.GetChain() == nil {
				validation = fmt.Errorf("node response requires chain")
			} else {
				validation = i.definitions.ValidateIncoming(&pb.Event{EventType: "message.created", Target: target, EventPayload: &pb.EventPayload{Kind: &pb.EventPayload_MessageCreated{MessageCreated: &pb.MessageCreatedPayload{Chain: item.Chain}}}})
			}

			if validation == nil {
				validation = i.definitions.WalkChain(item.Chain, target, adapter.ResourceVisitor{Media: func(source *pb.MediaSource) error {
					if incoming := source.GetIncomingRef(); incoming != nil {
						incoming.Token = p.opt.RegisterIncoming(i.registered, incoming)
					}
					return nil
				}})
			}

			if validation != nil {
				detail := fmt.Sprintf("items[%d]: %s", index, validation)
				if response.Err == nil {
					response.Err = &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, SafeMessage: detail}
				} else {
					response.Err = proto.CloneOf(response.Err)
					response.Err.SafeMessage += "; " + detail
				}
				continue
			}

			nodes = append(nodes, adapter.ForwardNode{OriginalIndex: index, Content: item})
		}
	}

	// 3. 有效节点与完整平台错误一起返回，供插件授权或管理调试继续读取。
	if response.Err != nil {
		return nodes, response.Err
	}
	if callError != nil {
		return nodes, &pb.ErrorInfo{Code: wire.CodeOf(callError), SafeMessage: callError.Error()}
	}
	return nodes, nil
}
