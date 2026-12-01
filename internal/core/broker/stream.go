package broker

import (
	"context"
	"crypto/rand"
	"sync"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/wire"
)

// serviceStream 归属于 calls 中的在途调用；mu 将序号检查、交付与 ACK 串行化。
// 接收方使用其 SDK 登记的 receiverID，提供方使用 Core 独立分配的 id。
type serviceStream struct {
	id            string
	receiverID    string
	encoding      pb.PayloadEncoding // 以下三项取自目标服务声明的增量契约，转发前写入。
	schemaID      string
	schemaVersion uint32
	mu            sync.Mutex
	sequence      uint64 // 只在收到成功 ACK 后推进，由 mu 保护。
}

func (b *Broker) streamCall(ctx context.Context, c router.Caller, in *wire.Inbound) wire.Response {
	if err := b.requireCapability(c, wire.CapabilityServiceStream); err != nil {
		return wire.Response{Err: err}
	}
	request := &pb.ServiceStreamCallRequest{}
	if err := decodePayload(in, request); err != nil {
		return wire.Response{Err: err}
	}
	if request.GetStreamId() == "" {
		return failure(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "stream_id is empty")
	}
	forward := *in
	forward.Target = request.GetTarget()
	forward.Payload = wire.Payload{Encoding: request.GetEncoding(), SchemaID: request.GetSchemaId(), SchemaVersion: request.GetSchemaVersion(), Bytes: request.GetPayload()}
	stream := &serviceStream{id: rand.Text(), receiverID: request.GetStreamId()}
	return b.call(ctx, c, &forward, nil, stream)
}

func (b *Broker) streamEmit(ctx context.Context, c router.Caller, in *wire.Inbound) wire.Response {
	// 1. 父附件由 Session 验证并恢复，流 ID 只提供关联，不赋予调用权限。
	if err := b.requireCapability(c, wire.CapabilityServiceStream); err != nil {
		return wire.Response{Err: err}
	}
	request := &pb.ServiceStreamDeltaRequest{}
	if err := decodePayload(in, request); err != nil {
		return wire.Response{Err: err}
	}
	parent, ok := in.ParentAttach.(*router.Invocation)
	if !ok {
		return failure(pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, "stream emit requires an active service parent call")
	}
	b.mu.Lock()
	origin, active := b.calls[parent]
	b.mu.Unlock()
	if !active || origin.stream == nil {
		return failure(pb.ErrorCode_ERROR_CODE_NOT_FOUND, "stream call is no longer active")
	}
	if origin.target != c {
		return failure(pb.ErrorCode_ERROR_CODE_PERMISSION_DENIED, "stream emit session does not own the parent call")
	}
	stream := origin.stream
	if request.GetStreamId() != stream.id {
		return failure(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "stream_id does not match the parent call")
	}
	// 2. 不持 Broker 锁等待 ACK；同一流只有一段能通过序号检查。
	stream.mu.Lock()
	defer stream.mu.Unlock()
	b.mu.Lock()
	_, active = b.calls[parent]
	b.mu.Unlock()
	if !active {
		return failure(pb.ErrorCode_ERROR_CODE_NOT_FOUND, "stream call is no longer active")
	}
	if request.GetSequence() != stream.sequence {
		return failure(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "stream sequence mismatch")
	}
	if request.GetEncoding() != stream.encoding || request.GetSchemaId() != stream.schemaID || request.GetSchemaVersion() != stream.schemaVersion {
		return failure(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "stream delta encoding or schema mismatch")
	}
	if stream.encoding == pb.PayloadEncoding_PAYLOAD_ENCODING_JSON && !validJSON(request.GetPayload()) {
		return failure(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "stream delta is not valid UTF-8 JSON")
	}
	// 3. 每段重新核对原接收方 Session，替换插件不能接收旧调用的数据。
	receiver, ok := b.router.PluginFor(origin.caller)
	if !ok || !receiver.Activated() {
		return failure(pb.ErrorCode_ERROR_CODE_UNAVAILABLE, "stream receiver session is no longer active")
	}
	request.StreamId = stream.receiverID
	encoded := encodePayload(request)
	if encoded.Err != nil {
		return encoded
	}
	response, err := receiver.Call(ctx, wire.Request{Target: wire.ServiceStreamDelta, Payload: encoded.Payload, TraceID: parent.TraceID, Deadline: in.Deadline})
	if response.Err != nil {
		return response
	}
	if err != nil {
		return failure(validate.PublicCode(wire.CodeOf(err)), err.Error())
	}
	ack := &pb.ServiceStreamDeltaResponse{}
	if err := decodePayload(&wire.Inbound{Payload: response.Payload}, ack); err != nil {
		return failure(pb.ErrorCode_ERROR_CODE_INTERNAL, "invalid stream receiver acknowledgment: "+err.GetSafeMessage())
	}
	stream.sequence++
	return response
}
