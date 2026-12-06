package message

import (
	"context"
	"fmt"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/adapter"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"google.golang.org/protobuf/proto"
)

// SetIncomingChain 绑定媒体 Store 的查询结果签发入口，复用入站链处理。
func (s *Service) SetIncomingChain(prepare func(*pb.MessageChain, router.Caller, *pb.Target, *adapter.Definitions) (*pb.MessageChain, error)) {
	s.prepareIncoming = prepare
}

// ReadNodes 按可信调用者、会话目标与实例账号准入查询，再为接收 Session 签发媒体。
// 管理调试直接返回已登记节点；授权失败只过滤对应节点，并以平台原始下标追加诊断，保留其他结果及原错。
func (s *Service) ReadNodes(ctx context.Context, caller router.Caller, in *wire.Inbound) wire.Response {
	// 1. 解码并校验节点查询，从可信父调用补全缺省目标。
	reject := func(code pb.ErrorCode, message string) wire.Response {
		return wire.Response{Err: &pb.ErrorInfo{Code: code, SafeMessage: message}}
	}
	request := &pb.ReadNodesRequest{}
	if in.Payload.Encoding != pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF || in.Payload.SchemaID != validate.SchemaID(request) || in.Payload.SchemaVersion != schemaVersion {
		return reject(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "expected ReadNodesRequest protobuf schema version 1")
	}
	if err := proto.Unmarshal(in.Payload.Bytes, request); err != nil {
		return reject(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, err.Error())
	}
	if err := validate.ReadNodes(request.Segment); err != nil {
		return reject(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, err.Error())
	}

	invocation, _ := in.ParentAttach.(*router.Invocation)
	var defaultTarget *pb.Target
	if invocation != nil {
		defaultTarget = invocation.DefaultTarget
	}
	target := request.To
	if target == nil {
		target = defaultTarget
	} else {
		completed, safe := s.adapters.Complete(target, defaultTarget)
		if safe != nil {
			return wire.Response{Err: safe}
		}
		target = completed
	}

	// 2. 权限和实例身份先于平台读取；调用期限沿用父请求预算。
	if target == nil {
		return reject(pb.ErrorCode_ERROR_CODE_NO_DEFAULT_TARGET, "no default target")
	}
	if safe := s.policy.CheckSend(ctx, caller.PluginID, invocation, target); safe != nil {
		return wire.Response{Err: safe}
	}
	instance, ok := s.adapters.Resolve(ctx, target.AdapterInstanceId)
	if !ok {
		return reject(pb.ErrorCode_ERROR_CODE_UNAVAILABLE, "adapter instance is unavailable")
	}
	if target.AdapterId != instance.AdapterID() || target.AccountId != instance.AccountID() {
		return reject(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "node target does not match instance")
	}
	reader, ok := instance.(adapter.NodesReader)
	if !ok {
		return reject(pb.ErrorCode_ERROR_CODE_UNSUPPORTED, "adapter instance does not support node reads")
	}
	if !in.Deadline.IsZero() {
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, in.Deadline)
		defer cancel()
	}

	// 3. 按接收身份处理已登记节点，单个签发失败不影响其余部分结果。
	nodes, safe := reader.ReadNodes(ctx, target, request.Segment)
	items := make([]*pb.ForwardItem, 0, len(nodes))

	// 管理调试返回对象 ID；插件逐节点签发，某个坏节点不妨碍其余部分结果授权。
	for _, node := range nodes {
		if caller.PluginID == router.DebugCallerID {
			items = append(items, node.Content)
			continue
		}
		chain := &pb.MessageChain{Segments: []*pb.Segment{{Data: &pb.Segment_Forward{Forward: &pb.ForwardSegment{Items: []*pb.ForwardItem{node.Content}}}}}}
		prepared, err := s.prepareIncoming(chain, caller, target, adapter.InstanceDefinitions(instance))
		if err != nil {
			detail := fmt.Sprintf("items[%d]: %s", node.OriginalIndex, err)
			if safe == nil {
				safe = messageQueryError(err)
				safe.SafeMessage = detail
			} else {
				safe = proto.CloneOf(safe)
				safe.SafeMessage += "; " + detail
			}
			continue
		}

		items = append(items, prepared.Segments[0].GetForward().Items[0])
	}

	// 4. 将有效部分结果与累计原错一起编码给调用者。
	result := &pb.ReadNodesResponse{Items: items}
	encoded, err := proto.Marshal(result)
	if err != nil {
		return reject(pb.ErrorCode_ERROR_CODE_INTERNAL, err.Error())
	}
	return wire.Response{Payload: wire.Payload{Encoding: pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF, SchemaID: validate.SchemaID(result), SchemaVersion: schemaVersion, Bytes: encoded}, Err: safe}
}
