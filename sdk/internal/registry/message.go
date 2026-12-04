package registry

import (
	"context"
	"errors"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/internal/convert"
	"github.com/AlonaBot/AlonaBot/sdk/message"
	"google.golang.org/protobuf/proto"
)

// Send 独立执行消息操作，保留原有校验与 Session 就绪门禁。
func Send(ctx context.Context, sid string, m message.Content, opts ...SendOption) (*message.SendResult, error) {
	options := &SendOptions{}
	for _, option := range opts {
		option(options)
	}
	target, err := convert.TargetToProto(sid, options.Via)
	if err != nil {
		return nil, err
	}
	return CallSend(ctx, target, m, nil, nil, options.RequireOriginalSegmentIndexes)
}

// CallSend 沿指定父调用执行消息操作，保留有效结果与错误。
func CallSend(ctx context.Context, to *pb.Target, m message.Content, parent *wire.Inbound, defaultTarget *pb.Target, requireOriginalSegmentIndexes bool) (*message.SendResult, error) {
	target := to
	if target == nil {
		target = defaultTarget
	}
	chain, err := convert.ContentToProto(m, target)
	if err != nil {
		return nil, err
	}
	request := &pb.SendRequest{To: to, Chain: chain, RequireOriginalSegmentIndexes: requireOriginalSegmentIndexes}
	return CallMessage(ctx, wire.ServiceSend, request, parent)
}

// CallMessage 沿指定父调用执行消息操作，保留有效结果与错误。
func CallMessage(ctx context.Context, target string, request proto.Message, parent *wire.Inbound) (*message.SendResult, error) {
	// 1. 取得已就绪的 Session，再发出已经校验过的消息请求。
	session, err := Session(ctx)
	if err != nil {
		return nil, err
	}
	encoded, err := proto.Marshal(request)
	if err != nil {
		return nil, errcode.InvalidArgument.New("encode " + string(request.ProtoReflect().Descriptor().Name()) + ": " + err.Error())
	}
	call := wire.Request{Target: target, Payload: wire.Payload{Encoding: pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF, SchemaID: validate.SchemaID(request), SchemaVersion: SchemaVersion, Bytes: encoded}}
	if parent != nil {
		call.ParentCallID = parent.CallID
		call.TraceID = parent.TraceID
	}
	response, callError := session.Call(ctx, call)

	// 2. 错误与部分成功可以同时出现，先保留有效回执。
	var result *message.SendResult
	if response.Payload.SchemaID != "" {
		decoded := &pb.SendResult{}
		if err := Decode(response.Payload, decoded); err != nil {
			return nil, errcode.Internal.New(err.Error())
		}
		result = convert.SendResultFromProto(decoded)
	}
	if callError != nil {
		info := callError.(*wire.CallError).ErrorInfo
		return result, &errcode.Error{Code: errcode.Code(validate.PublicCode(info.GetCode())), Message: info.GetSafeMessage()}
	}
	return result, nil
}

// Edit 独立执行消息操作，保留原有校验与 Session 就绪门禁。
func Edit(ctx context.Context, ref string, m message.Content) (*message.SendResult, error) {
	return CallEdit(ctx, ref, m, nil)
}

// CallEdit 沿指定父调用执行消息操作，保留有效结果与错误。
func CallEdit(ctx context.Context, ref string, m message.Content, parent *wire.Inbound) (*message.SendResult, error) {
	target, id, err := convert.RefToProto(ref)
	if err != nil {
		return nil, err
	}
	chain, err := convert.ContentToProto(m, target)
	if err != nil {
		return nil, err
	}
	return CallMessage(ctx, wire.ServiceEdit, &pb.EditRequest{To: target, PlatformMessageId: id, Chain: chain}, parent)
}

// Delete 独立执行消息操作，保留原有校验与 Session 就绪门禁。
func Delete(ctx context.Context, refs ...string) (*message.DeleteResult, error) {
	return CallDelete(ctx, refs, nil)
}

// CallDelete 沿指定父调用执行消息操作，保留有效结果与错误。
func CallDelete(ctx context.Context, refs []string, parent *wire.Inbound) (*message.DeleteResult, error) {
	// 1. 在取得 Session 和发送 RPC 前校验全部句柄。
	request, err := convert.DeleteRequestToProto(refs)
	if err != nil {
		return nil, err
	}
	session, err := Session(ctx)
	if err != nil {
		return nil, err
	}
	encoded, err := proto.Marshal(request)
	if err != nil {
		return nil, errcode.InvalidArgument.New("encode DeleteRequest: " + err.Error())
	}
	call := wire.Request{Target: wire.ServiceDelete, Payload: wire.Payload{Encoding: pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF, SchemaID: validate.SchemaID(request), SchemaVersion: SchemaVersion, Bytes: encoded}}
	if parent != nil {
		call.ParentCallID = parent.CallID
		call.TraceID = parent.TraceID
	}
	response, callError := session.Call(ctx, call)

	// 2. 先保留有效逐项结果，再返回同时出现的安全错误。
	var result *message.DeleteResult
	if response.Payload.SchemaID != "" {
		decoded := &pb.DeleteResult{}
		if err := Decode(response.Payload, decoded); err != nil {
			return nil, errcode.Internal.New(err.Error())
		}
		result = convert.DeleteResultFromProto(decoded)
	}
	if callError != nil {
		info := callError.(*wire.CallError).ErrorInfo
		return result, &errcode.Error{Code: errcode.Code(validate.PublicCode(info.GetCode())), Message: info.GetSafeMessage()}
	}
	return result, nil
}

// ReadNodes 独立执行消息操作，保留原有校验与 Session 就绪门禁。
func ReadNodes(ctx context.Context, sid string, segment message.ForwardSegment, opts ...SendOption) ([]message.ForwardItem, error) {
	target, err := MessageTarget(sid, opts)
	if err != nil {
		return nil, err
	}
	return CallReadNodes(ctx, target, target, segment, nil)
}

// CallReadNodes 沿指定父调用执行消息操作，保留有效结果与错误。
func CallReadNodes(ctx context.Context, to, target *pb.Target, segment message.ForwardSegment, parent *wire.Inbound) ([]message.ForwardItem, error) {
	if segment.PlatformForwardID != "" {
		segment.Items = nil // 已展开结果再次查询时只提交平台资源标识。
	}
	chain, err := convert.ChainToProto(message.Chain{segment}, target)
	if err != nil {
		return nil, err
	}
	request := &pb.ReadNodesRequest{To: to, Segment: chain.Segments[0].GetForward()}
	if err := validate.ReadNodes(request.Segment); err != nil {
		return nil, errcode.InvalidArgument.New(err.Error())
	}
	session, err := Session(ctx)
	if err != nil {
		return nil, err
	}
	payload, err := messagePayload(request)
	if err != nil {
		return nil, err
	}
	call := wire.Request{Target: wire.ServiceReadNodes, Payload: payload}
	if parent != nil {
		call.ParentCallID = parent.CallID
		call.TraceID = parent.TraceID
	}
	response, callError := session.Call(ctx, call)
	var nodes []message.ForwardItem
	if response.Payload.SchemaID != "" {
		decoded := &pb.ReadNodesResponse{}
		if err := Decode(response.Payload, decoded); err != nil {
			return nil, errcode.Internal.New(err.Error())
		}
		nodes = convert.ChainFromProto(&pb.MessageChain{Segments: []*pb.Segment{{Data: &pb.Segment_Forward{Forward: &pb.ForwardSegment{Items: decoded.Items}}}}}, target)[0].(message.ForwardSegment).Items
	}
	if response.Err != nil {
		return nodes, convert.ErrorFromProto(response.Err)
	}
	if callError != nil {
		return nodes, errcode.Code(wire.CodeOf(callError)).New(callError.Error())
	}
	return nodes, nil
}

// DescribeMessage 独立执行消息操作，保留原有校验与 Session 就绪门禁。
func DescribeMessage(ctx context.Context, to string, opts ...SendOption) (*message.OutboundDescription, error) {
	target, err := MessageTarget(to, opts)
	if err != nil {
		return nil, err
	}
	return CallDescribeMessage(ctx, target, nil)
}

// CheckMessage 独立执行消息操作，保留原有校验与 Session 就绪门禁。
func CheckMessage(ctx context.Context, to string, content message.Content, opts ...SendOption) (message.SupportStatus, error) {
	target, err := MessageTarget(to, opts)
	if err != nil {
		return message.SupportUnknown, err
	}
	return CallCheckMessage(ctx, target, content, nil)
}

// MessageTarget 沿指定父调用执行消息操作，保留有效结果与错误。
func MessageTarget(to string, opts []SendOption) (*pb.Target, error) {
	options := &SendOptions{}
	for _, option := range opts {
		option(options)
	}
	if options.RequireOriginalSegmentIndexes {
		return nil, errcode.InvalidArgument.New("message queries only accept Via")
	}
	return convert.TargetToProto(to, options.Via)
}

// CallDescribeMessage 沿指定父调用执行消息操作，保留有效结果与错误。
func CallDescribeMessage(ctx context.Context, target *pb.Target, parent *wire.Inbound) (*message.OutboundDescription, error) {
	result := &pb.MessageDescription{}
	present, err := CallMessageQuery(ctx, wire.ServiceDescribeMessage, &pb.DescribeMessageRequest{To: target}, result, parent)
	if !present {
		return nil, err
	}
	return convert.OutboundDescriptionFromProto(result), err
}

// CallCheckMessage 沿指定父调用执行消息操作，保留有效结果与错误。
func CallCheckMessage(ctx context.Context, target *pb.Target, content message.Content, parent *wire.Inbound) (message.SupportStatus, error) {
	chain, err := convert.ContentToProto(content, target)
	if err != nil {
		return message.SupportUnknown, err
	}
	result := &pb.CheckMessageResponse{}
	_, err = CallMessageQuery(ctx, wire.ServiceCheckMessage, &pb.CheckMessageRequest{To: target, Chain: chain}, result, parent)
	return convert.SupportStatusFromProto(result.Status), err
}

// CallMessageQuery 沿指定父调用执行消息操作，保留有效结果与错误。
func CallMessageQuery(ctx context.Context, name string, request, result proto.Message, parent *wire.Inbound) (bool, error) {
	// 1. 使用已激活的 Session，沿可信父调用关联 Trace 和回复许可。
	session, err := Session(ctx)
	if err != nil {
		return false, err
	}
	payload, err := messagePayload(request)
	if err != nil {
		return false, err
	}
	call := wire.Request{Target: name, Payload: payload}
	if parent != nil {
		call.ParentCallID = parent.CallID
		call.TraceID = parent.TraceID
	}
	response, callError := session.Call(ctx, call)

	// 2. 分别解码安全错误和有效载荷，解码失败时保留已有错误。
	var publicError error
	if response.Err != nil {
		publicError = convert.ErrorFromProto(response.Err)
	} else if callError != nil {
		publicError = errcode.Code(wire.CodeOf(callError)).New(callError.Error())
	}
	present := response.Payload.SchemaID != ""
	if present {
		if err := Decode(response.Payload, result); err != nil {
			return false, errors.Join(publicError, errcode.Internal.New(err.Error()))
		}
	} else if publicError == nil {
		return false, errcode.Internal.New("message query response is missing")
	}
	return present, publicError
}

func messagePayload(message proto.Message) (wire.Payload, error) {
	encoded, err := proto.Marshal(message)
	return wire.Payload{Encoding: pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF, SchemaID: validate.SchemaID(message), SchemaVersion: SchemaVersion, Bytes: encoded}, err
}
