package message

import (
	"context"
	"time"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/adapter"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/core/tracing"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"google.golang.org/protobuf/proto"
)

const editCapability = "message.edit"

// Edit 按 Send 的目标准入规则校验编辑请求，再由支持编辑的实例修改原消息。
// Adapter 返回的回执和错误完整转发；失败时保持单次编辑，不发送新消息。
func (s *Service) Edit(ctx context.Context, caller router.Caller, in *wire.Inbound) (reply wire.Response) {
	ctx, span := tracing.StartRequest(ctx, tracing.Step{Category: tracing.Send, Operation: wire.ServiceEdit, Source: caller.PluginID}, in)
	var receipt *pb.SendResult
	defer func() { span.End(tracing.Receipt(reply, receipt)) }()
	ctx, cancel := s.requestContext(ctx, in)
	defer cancel()
	ctx = wire.WithTraceID(ctx, in.TraceID)

	// 1. 取得可信默认目标，校验协议载荷。
	invocation, _ := in.ParentAttach.(*router.Invocation)
	var defaultTarget *pb.Target
	if invocation != nil {
		defaultTarget = invocation.DefaultTarget
	}
	target := defaultTarget
	reject := func(code pb.ErrorCode, message string) wire.Response {
		return editRejected(target, &pb.ErrorInfo{Code: code, SafeMessage: message})
	}
	if invocation != nil && invocation.SendForbidden {
		return reject(pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, "editing is forbidden in outbound hooks")
	}
	request := &pb.EditRequest{}
	if in.Payload.Encoding != pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF || in.Payload.SchemaID != validate.SchemaID(request) || in.Payload.SchemaVersion != schemaVersion {
		return reject(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "expected EditRequest protobuf schema version 1")
	}
	if err := proto.Unmarshal(in.Payload.Bytes, request); err != nil {
		return reject(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "invalid EditRequest protobuf: "+err.Error())
	}
	clearMarkdownOrigins(request.Chain)

	// 2. 显式目标先补齐实例与账号，再按与 Send 相同的规则检查许可。
	if request.To != nil {
		completed, completionError := s.adapters.Complete(request.To)
		if completionError != nil {
			return editRejected(request.To, completionError)
		}
		target = completed
	}
	if target == nil {
		return reject(pb.ErrorCode_ERROR_CODE_NO_DEFAULT_TARGET, "no default target")
	}
	if safe := s.policy.CheckSend(ctx, caller.PluginID, invocation, target); safe != nil {
		// 准入拒绝只回传调用方已知的目标，避免带出补齐的实例身份。
		rejectedTarget := request.To
		if rejectedTarget == nil {
			rejectedTarget = defaultTarget
		}
		return editRejected(rejectedTarget, safe)
	}

	// 3. 校验待编辑的原平台消息 ID。
	if request.PlatformMessageId == "" {
		return reject(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "platform_message_id is empty")
	}

	// 4. 固定实例并检查编辑链、能力及接口，再延续文本回复修饰。
	instance, ok := s.adapters.Resolve(ctx, target.GetAdapterInstanceId())
	if !ok {
		return reject(pb.ErrorCode_ERROR_CODE_UNAVAILABLE, "adapter instance is unavailable")
	}
	if target.GetAdapterId() != instance.AdapterID() || target.GetAccountId() != instance.AccountID() {
		return reject(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "target adapter or account does not match instance")
	}
	if safe := s.checkEdit(ctx, request.Chain, instance); safe != nil {
		return editRejected(target, safe)
	}
	editor, safe := editingInstance(instance)
	if safe != nil {
		return editRejected(target, safe)
	}

	// 自动回复修饰只延续文本正文；扩展正文保持其定义原生载荷。
	if editText(request.Chain) {
		chain, safe := s.preserveReply(caller, target, request.PlatformMessageId, request.Chain, instance)
		if safe != nil {
			return editRejected(target, safe)
		}
		request.Chain = chain
	}
	if safe := s.checkEdit(ctx, request.Chain, instance); safe != nil {
		return editRejected(target, safe)
	}

	// 5. 改写后仍须符合编辑片段限制，拒绝时不签发按钮、不调用平台。
	if safe := s.rewriteBeforeEdit(ctx, caller, target, instance, request, invocation); safe != nil {
		return editRejected(target, safe)
	}

	// 6. 最终正文完成全部只读门禁后，再签发按钮并取得媒体消费租约。
	if safe := s.checkEdit(ctx, request.Chain, instance); safe != nil {
		return editRejected(target, safe)
	}
	if safe := s.validateResources(ctx, target, instance, request.Chain); safe != nil {
		return editRejected(target, safe)
	}
	authorized, needed, safe := s.authorizeResources(ctx, caller, target, instance, request.Chain)
	if safe != nil {
		return editRejected(target, safe)
	}
	if safe := s.checkPreparation(ctx, instance, target, authorized, needed); safe != nil {
		return editRejected(target, safe)
	}
	request.Chain = authorized
	if err := s.issueResources(ctx, caller, target, instance, request.Chain); err != nil {
		return editRejected(target, rejectError(target, err).Err)
	}
	release, err := s.leaseResources(ctx, caller, target, instance, request.Chain)
	defer release()
	if err != nil {
		return editRejected(target, rejectError(target, err).Err)
	}
	var complete func(*pb.SendResult, *pb.ErrorInfo)
	if s.hooks != nil {
		var release func()
		var err error
		complete, release, err = s.hooks.PrepareAfterSend(ctx, caller, pb.SendOperation_SEND_OPERATION_EDIT, request.PlatformMessageId, target, request.Chain, invocation)
		if err != nil {
			return editRejected(target, rejectError(target, err).Err)
		}
		defer release()
	}
	if err := ctx.Err(); err != nil {
		return editRejected(target, rejectError(target, err).Err)
	}

	// 7. 执行唯一一次编辑，观察 Hook 的结果不改变平台回执与错误。
	started := time.Now()
	result, safe := editor.Edit(ctx, target, request.PlatformMessageId, request.Chain)
	receipt = result
	if complete != nil {
		complete(result, safe)
	}
	if s.observe != nil {
		s.observe(ctx, in.TraceID, "edit", target, request.Chain, result, safe, time.Since(started))
	}
	return response(result, safe)
}

// editingInstance 返回同时声明编辑能力且实现编辑接口的实例。
func editingInstance(instance adapter.Instance) (adapter.Editor, *pb.ErrorInfo) {
	supported := false
	for _, capability := range instance.Capabilities() {
		if capability.GetName() == editCapability && capability.GetSupported() {
			supported = true
			break
		}
	}
	editor, ok := instance.(adapter.Editor)
	if !supported || !ok {
		return nil, &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_UNSUPPORTED, SafeMessage: "adapter instance does not support message editing"}
	}
	return editor, nil
}

// rewriteBeforeEdit 逐次校验出站 Hook 的编辑链，仅在 Hook 成功并返回链时替换 request.Chain。
func (s *Service) rewriteBeforeEdit(ctx context.Context, caller router.Caller, target *pb.Target, instance adapter.Instance, request *pb.EditRequest, invocation *router.Invocation) *pb.ErrorInfo {
	check := func(chain *pb.MessageChain) *pb.ErrorInfo {
		if safe := s.checkEdit(ctx, chain, instance); safe != nil {
			return safe
		}
		if safe := s.checkRenderedChain(ctx, chain, target, instance); safe != nil {
			return safe
		}
		if safe := s.checkFormatPolicies(ctx, instance, chain, target); safe != nil {
			return safe
		}
		authorized, needed, safe := s.authorizeResources(ctx, caller, target, instance, chain)
		if safe != nil {
			return safe
		}
		return s.checkPreparation(ctx, instance, target, authorized, needed)
	}
	if s.hooks == nil {
		return nil
	}

	previousHook := proto.CloneOf(request.Chain)
	chain, safe := s.hooks.BeforeSend(ctx, pb.SendOperation_SEND_OPERATION_EDIT, request.PlatformMessageId, target, request.Chain, invocation, func(chain *pb.MessageChain) *pb.ErrorInfo {
		if safe := s.completeReferences(instance, chain, target); safe != nil {
			return safe
		}
		restoreEquivalentMarkdownOrigins(previousHook, chain)
		if safe := check(chain); safe != nil {
			return safe
		}
		previousHook = proto.CloneOf(chain)
		return nil
	})
	if safe != nil {
		return safe
	}
	if chain != nil {
		request.Chain = chain
	}
	return nil
}

// checkEditChain 检查已渲染链恰有一条 text 或 extension 正文及可选按钮，入参保持原值。
// 通用结构或编辑组合无效时返回 INVALID_ARGUMENT；扩展声明与平台支持策略由调用者另行核对。
func checkEditChain(chain *pb.MessageChain) *pb.ErrorInfo {
	invalid := func(message string) *pb.ErrorInfo {
		return &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, SafeMessage: message}
	}

	// 1. 先校验通用结构，包括片段字段、引用和按钮数量。
	if err := validate.Chain(chain); err != nil {
		return invalid(err.Error())
	}

	// 2. 再限定编辑正文的类型和数量，按钮沿用通用结构的约束。
	bodies := 0
	for _, segment := range chain.Segments {
		switch segment.GetData().(type) {
		case *pb.Segment_Text, *pb.Segment_Extension:
			bodies++
		case *pb.Segment_Buttons:
			// buttons 的数量和内容已由 validate.Chain 校验。
		default:
			return invalid("edit chain allows one text or extension body and optional buttons")
		}
	}
	if bodies != 1 {
		return invalid("edit chain requires exactly one text or extension body")
	}
	return nil
}

// editText 报告链的正文是否为渲染后的文本；扩展正文沿用原生载荷，不添加文本修饰。
func editText(chain *pb.MessageChain) bool {
	for _, segment := range chain.Segments {
		if segment.GetText() != nil {
			return true
		}
	}
	return false
}

// editRejected 生成含单项拒绝回执的编辑响应，同时保留顶层错误。
func editRejected(target *pb.Target, safe *pb.ErrorInfo) wire.Response {
	return response(&pb.SendResult{
		Status: pb.SendStatus_SEND_STATUS_REJECTED, Target: target,
		PartResults: []*pb.PartResult{{Status: pb.PartStatus_PART_STATUS_REJECTED, Error: safe}},
	}, safe)
}

// checkEdit 将 chain 的 Markdown 片段替换为渲染文本，再检查编辑专属结构；其余字段保持原值。
func (s *Service) checkEdit(ctx context.Context, chain *pb.MessageChain, instance adapter.Instance) *pb.ErrorInfo {
	rendered, safe := s.renderMarkdown(ctx, chain, instance)
	if safe != nil {
		return safe
	}
	if rendered != chain {
		chain.Segments = rendered.Segments
	}
	return checkEditChain(chain)
}
