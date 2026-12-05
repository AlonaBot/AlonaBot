package message

import (
	"context"
	"errors"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/adapter"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"google.golang.org/protobuf/proto"
)

func (s *Service) walkResources(instance adapter.Instance, chain *pb.MessageChain, target *pb.Target, visit adapter.ResourceVisitor) error {
	return adapter.InstanceDefinitions(instance).WalkChain(chain, target, visit)
}

func resourceChain(segments ...*pb.Segment) *pb.MessageChain {
	return &pb.MessageChain{Segments: append([]*pb.Segment{{Data: &pb.Segment_Text{Text: &pb.TextSegment{Text: "resource"}}}}, segments...)}
}

func resourceError(safe *pb.ErrorInfo) error {
	if safe == nil {
		return nil
	}
	return &wire.CallError{ErrorInfo: safe}
}

func (s *Service) checkResourceFormats(instance adapter.Instance, description *pb.MessageDescription, chain *pb.MessageChain, target *pb.Target) *pb.ErrorInfo {
	err := adapter.InstanceDefinitions(instance).CheckFormats(chain, target, description, false)

	if err != nil {
		return resourceValidationError(err)
	}
	return nil
}

func (s *Service) issueResources(ctx context.Context, caller router.Caller, target *pb.Target, instance adapter.Instance, chain *pb.MessageChain) error {
	if s.issue == nil {
		return nil
	}

	// 1. 收集全部键盘，沿既有签发入口一次核对全部动作并提交映射。
	var keyboards []*pb.ButtonsSegment
	err := s.walkResources(instance, chain, target, adapter.ResourceVisitor{Buttons: func(buttons *pb.ButtonsSegment) error {
		keyboards = append(keyboards, buttons)
		return nil
	}})
	if err != nil {
		return err
	}
	if len(keyboards) == 0 {
		return s.issue(ctx, caller, target, chain)
	}
	request := resourceChain()
	for _, keyboard := range keyboards {
		request.Segments = append(request.Segments, &pb.Segment{Data: &pb.Segment_Buttons{Buttons: keyboard}})
	}
	if err := s.issue(ctx, caller, target, request); err != nil {
		return err
	}

	// 2. 同一 Schema 以固定字段顺序回写，扩展原生 JSON 继续保留 CoreToken。
	index := 0
	return s.walkResources(instance, chain, target, adapter.ResourceVisitor{Buttons: func(buttons *pb.ButtonsSegment) error {
		issued := proto.CloneOf(keyboards[index])
		proto.Reset(buttons)
		proto.Merge(buttons, issued)
		index++
		return nil
	}})
}

func (s *Service) checkReference(reference *pb.ReferenceSegment, target *pb.Target) error {
	if reference.Target != nil {
		completed, safe := s.adapters.Complete(reference.Target, target)
		if safe != nil {
			return resourceError(safe)
		}
		reference.Target = completed
	}
	return validate.Chain(resourceChain(&pb.Segment{Data: &pb.Segment_Reference{Reference: reference}}))
}

func resourceValidationError(err error) *pb.ErrorInfo {
	var validation *validate.Error
	if errors.As(err, &validation) {
		return &pb.ErrorInfo{Code: validation.Code, SafeMessage: validation.Message}
	}
	var call *wire.CallError
	if errors.As(err, &call) {
		return call.ErrorInfo
	}
	return &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, SafeMessage: err.Error()}
}
