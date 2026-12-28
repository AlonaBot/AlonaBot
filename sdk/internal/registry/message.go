package registry

import (
	"context"
	"errors"
	"slices"
	"time"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/internal/convert"
	"github.com/AlonaBot/AlonaBot/sdk/message"
	"google.golang.org/protobuf/proto"
)

// Send independently delivers content to the session and preserves partial results.
func Send(ctx context.Context, sid string, m message.Content, options SendOptions) (*message.SendResult, error) {
	target, err := convert.TargetToProto(sid)
	if err != nil {
		return nil, err
	}
	return CallSend(ctx, target, m, nil, nil, options)
}

// CallSend sends content with the specified options and parent invocation, preserving partial results.
func CallSend(ctx context.Context, to *pb.Target, m message.Content, parent *wire.Inbound, defaultTarget *pb.Target, options SendOptions) (*message.SendResult, error) {
	target := to
	if target == nil {
		target = defaultTarget
	}
	chain, err := convert.ContentToProto(m, target)
	if err != nil {
		return nil, err
	}
	request := &pb.SendRequest{
		To: to, Chain: chain, KeepSegmentIndexes: options.KeepSegmentIndexes, ReplyConfig: options.ReplyConfig, ForwardConfig: options.ForwardConfig,
		Mention: options.Mention, Quote: options.Quote, Prefix: options.Prefix, ForwardThreshold: int64(options.ForwardThreshold),
	}
	return callMessage(ctx, wire.ServiceSend, request, parent, sendDeadline(ctx, chain))
}

// sendDeadline lets media uploads use the caller's whole budget instead of the default request timeout.
// Extensions count as media because their payloads can carry media sources.
func sendDeadline(ctx context.Context, chain *pb.MessageChain) time.Time {
	media := slices.ContainsFunc(chain.GetSegments(), func(segment *pb.Segment) bool {
		return segment.GetImage() != nil || segment.GetVideo() != nil || segment.GetVoice() != nil || segment.GetFile() != nil || segment.GetForward() != nil || segment.GetExtension() != nil
	})
	if deadline, ok := ctx.Deadline(); ok && media {
		return deadline
	}
	return time.Time{}
}

// CallMessage sends a message operation with the optional parent and decodes a receipt even when Core returns an error.
func CallMessage(ctx context.Context, target string, request proto.Message, parent *wire.Inbound) (*message.SendResult, error) {
	return callMessage(ctx, target, request, parent, time.Time{})
}

// callMessage uses the default request timeout when deadline is zero.
func callMessage(ctx context.Context, target string, request proto.Message, parent *wire.Inbound, deadline time.Time) (*message.SendResult, error) {
	// 1. Encode the validated request and send it on the active Session, attaching the parent when supplied.
	session, err := WireSession(ctx)
	if err != nil {
		return nil, err
	}
	payload, err := EncodeProtoPayload(request)
	if err != nil {
		return nil, errcode.InvalidArgument.New("encode " + string(request.ProtoReflect().Descriptor().Name()) + ": " + err.Error())
	}
	call := wire.Request{Target: target, Payload: payload, Deadline: deadline}
	if parent != nil {
		call.ParentCallID = parent.CallID
		call.TraceID = parent.TraceID
	}
	response, callError := session.Call(ctx, call)

	// 2. Decode the receipt before returning the public call error so partial success remains visible.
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

// Edit edits the referenced message without a parent invocation.
func Edit(ctx context.Context, ref string, m message.Content) (*message.SendResult, error) {
	return CallEdit(ctx, ref, m, nil)
}

// CallEdit validates the reference and replacement chain before asking Core to edit the message.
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

// Delete retracts the references without a parent invocation.
func Delete(ctx context.Context, refs ...string) (*message.DeleteResult, error) {
	return CallDelete(ctx, refs, nil)
}

// CallDelete retracts messages from one chat and preserves per-message results alongside any error.
func CallDelete(ctx context.Context, refs []string, parent *wire.Inbound) (*message.DeleteResult, error) {
	// 1. Validate all references before opening a call on the active Session.
	request, err := convert.DeleteRequestToProto(refs)
	if err != nil {
		return nil, err
	}
	session, err := WireSession(ctx)
	if err != nil {
		return nil, err
	}
	payload, err := EncodeProtoPayload(request)
	if err != nil {
		return nil, errcode.InvalidArgument.New("encode DeleteRequest: " + err.Error())
	}
	call := wire.Request{Target: wire.ServiceDelete, Payload: payload}
	if parent != nil {
		call.ParentCallID = parent.CallID
		call.TraceID = parent.TraceID
	}
	response, callError := session.Call(ctx, call)

	// 2. Decode any per-message results before returning the public call error.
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

// CallReadNodes expands a platform forward or message references, preserving any nodes returned with an error.
func CallReadNodes(ctx context.Context, to, target *pb.Target, segment message.ForwardSegment, parent *wire.Inbound) ([]message.ForwardItem, error) {
	// 1. Encode and validate the resource to expand.
	if segment.PlatformForwardID != "" {
		segment.Items = nil // Send only the platform handle when reopening a previously expanded forward.
	}
	chain, err := convert.ChainToProto(message.Chain{segment}, target)
	if err != nil {
		return nil, err
	}
	request := &pb.ReadNodesRequest{To: to, Segment: chain.Segments[0].GetForward()}
	if err := validate.ReadNodes(request.Segment); err != nil {
		return nil, errcode.InvalidArgument.New(err.Error())
	}

	// 2. Send the request on the active Session with its parent invocation.
	session, err := WireSession(ctx)
	if err != nil {
		return nil, err
	}
	payload, err := EncodeProtoPayload(request)
	if err != nil {
		return nil, err
	}
	call := wire.Request{Target: wire.ServiceReadNodes, Payload: payload}
	if parent != nil {
		call.ParentCallID = parent.CallID
		call.TraceID = parent.TraceID
	}
	response, callError := session.Call(ctx, call)

	// 3. Decode returned nodes before exposing any error.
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

// MessageFormats queries the target's formats through the component's active Session.
func MessageFormats(ctx context.Context, sid string) (*message.OutboundDescription, error) {
	target, err := convert.TargetToProto(sid)
	if err != nil {
		return nil, err
	}
	return CallDescribeMessage(ctx, target, nil)
}

// CallDescribeMessage queries the formats for target. A supplied parent preserves reply authorization.
func CallDescribeMessage(ctx context.Context, target *pb.Target, parent *wire.Inbound) (*message.OutboundDescription, error) {
	result := &pb.MessageDescription{}
	present, err := CallMessageQuery(ctx, wire.ServiceDescribeMessage, &pb.DescribeMessageRequest{To: target}, result, parent)
	if !present {
		return nil, err
	}
	return convert.OutboundDescriptionFromProto(result), err
}

// CallMessageQuery calls a message query and decodes its response into result. The boolean reports whether decoding yielded a payload.
func CallMessageQuery(ctx context.Context, name string, request, result proto.Message, parent *wire.Inbound) (bool, error) {
	// 1. Send the query on the active Session. The parent binds the trace and any reply authorization.
	session, err := WireSession(ctx)
	if err != nil {
		return false, err
	}
	payload, err := EncodeProtoPayload(request)
	if err != nil {
		return false, err
	}
	call := wire.Request{Target: name, Payload: payload}
	if parent != nil {
		call.ParentCallID = parent.CallID
		call.TraceID = parent.TraceID
	}
	response, callError := session.Call(ctx, call)

	// 2. Decode the payload and error independently, preserving the call error if the payload also fails to decode.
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
