package message

import (
	"context"
	"errors"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/adapter"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
	"google.golang.org/protobuf/proto"
)

// walkResources 按实例冻结定义访问资源，扩展 PayloadJson 可能随访问器写回；普通链允许实例缺少扩展定义。
func (s *Service) walkResources(instance adapter.Instance, chain *pb.MessageChain, target *pb.Target, visit adapter.ResourceVisitor) error {
	return adapter.InstanceDefinitions(instance).WalkChain(chain, target, visit)
}

// resourceChain 将附着资源放入含文本正文的合成链，供标准结构校验与按钮签发复用。
func resourceChain(segments ...*pb.Segment) *pb.MessageChain {
	return &pb.MessageChain{Segments: append([]*pb.Segment{{Data: &pb.Segment_Text{Text: &pb.TextSegment{Text: "resource"}}}}, segments...)}
}

// resourceError 将安全错误转为可沿资源路径包装的调用错误；nil 保持为成功。
func resourceError(safe *pb.ErrorInfo) error {
	if safe == nil {
		return nil
	}
	return &wire.CallError{ErrorInfo: safe}
}

// issueResources 统一签发所有标准与扩展键盘，再按资源顺序更新链中的 CoreToken。
// 签发失败时不回写 token；遍历到的扩展 JSON 可能已经规范化。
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

// checkReference 补齐并检查非 nil 引用的 Target；结构失败时保留已补齐的目标。
func (s *Service) checkReference(reference *pb.ReferenceSegment, target *pb.Target) error {
	// 原生 JSON 引用中的句柄没有账号字段；解码成协议目标后在同一次遍历补齐。
	if reference.Target != nil && (reference.Target.AccountId == "" || reference.Target.AdapterId == "") {
		completed, safe := s.adapters.Complete(reference.Target)
		if safe != nil {
			return resourceError(safe)
		}
		if completed.GetAdapterId() == "" || completed.GetAccountId() == "" {
			return resourceError(&pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, SafeMessage: "reference target instance is unavailable"})
		}
		reference.Target = completed
	}
	return validate.Chain(resourceChain(&pb.Segment{Data: &pb.Segment_Reference{Reference: reference}}))
}

// resourceValidationError 从包装链取出协议错误，非分类错误以资源载荷无效返回。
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
