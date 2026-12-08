package broker

import (
	"context"
	"crypto/rand"
	"sync"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/core/tracing"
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

// streamCall 处理 core.service.stream.call：将 request 中的目标调用交给 [Broker.call]，
// 定位、授权、准入、取消与最终结果都与普通服务调用相同，另为本次调用登记一条增量流。
// 提供方收到 Core 分配的流 ID；它经 streamEmit 推送的增量以调用方给出的 stream_id 交付回调用方。
// 调用方 Session 已失效时返回 UNAVAILABLE；调用方或目标 Session 未协商 service_stream 时返回 UNSUPPORTED；
// stream_id 为空、载荷不符或目标服务未声明增量 Schema 时返回 INVALID_ARGUMENT。
func (b *Broker) streamCall(ctx context.Context, c router.Caller, in *wire.Inbound) (response wire.Response) {
	ctx, span := tracing.StartRequest(ctx, tracing.Step{Category: tracing.Service, Operation: wire.ServiceStreamCall, Source: c.PluginID}, in)
	forwarded := false
	defer func() {
		if !forwarded {
			span.End(tracing.Result(response, nil))
		}
	}()
	if err := b.requireCapability(c, validate.CapabilityServiceStream); err != nil {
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

	forwarded = true
	return b.call(ctx, c, &forward, nil, stream)
}

// streamEmit 处理 core.service.stream.emit：将提供方的一段增量转发给原调用方，收到对方成功 ACK 后才返回并推进序号。
// 增量必须来自正在处理该流式父调用的目标 Session，stream_id、从 0 起连续的序号以及编码和 Schema 都须与流一致；
// 同一流的增量逐段串行处理。
// 未协商 service_stream 时返回 UNSUPPORTED；不在服务父调用中时返回 FAILED_PRECONDITION；
// 父调用已结束或不是流式调用时返回 NOT_FOUND；Session 不拥有父调用时返回 PERMISSION_DENIED；
// stream_id、序号、编码、Schema 或 JSON 内容不符时返回 INVALID_ARGUMENT；原调用方 Session 已失效时返回 UNAVAILABLE；
// 接收方返回的错误原样返回，ACK 无法解码时返回 INTERNAL。
func (b *Broker) streamEmit(ctx context.Context, c router.Caller, in *wire.Inbound) wire.Response {
	// 1. 确认发送方持有在途的父调用：父调用由 Session 从已验证的附件恢复，且必须由本 Session 接收；stream_id 只用来核对是同一条流，本身不授予任何权限。
	if err := b.requireCapability(c, validate.CapabilityServiceStream); err != nil {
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

	// 2. 持有本流的 stream.mu 直到 ACK 返回，同一条流的分段因此逐段处理、序号逐一递增；
	// b.mu 只在复查父调用是否仍在途时短暂持有，等待 ACK 期间不占用。随后校验序号、编码、Schema 与 JSON 载荷。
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

	// 3. 每段都重新查找原调用方当前的 Session，插件被替换后新 Session 收不到旧调用的分段；ACK 成功后序号加一。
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
	tracing.From(ctx).AcceptDelta()
	return response
}
