// Package message 实现 Core 消息发送与编辑服务的目标准入和回执转发。
//
// [Service] 提供出站描述及只读预检，并根据可信父调用的原目标或持久化的实例许可准入。
// 发送先校验载荷、目标和消息链，再执行出站 Hook、准备媒体消费租约并由注册的 Adapter 实例执行发送；
// 结果与错误同时保留。
// 编辑接受单条文本或已声明扩展及可选按钮，实例须声明能力并实现 adapter.Editor；
// 撤回逐项返回结果，实例须声明能力并实现 adapter.Deleter。
package message

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/AlonaBot/AlonaBot/contracts/markdown"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/adapter"
	"github.com/AlonaBot/AlonaBot/internal/core/policy"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"google.golang.org/protobuf/proto"
	"gorm.io/gorm"
)

// schemaVersion 是 Core 消息服务请求与响应的 Protobuf 载荷版本。
const schemaVersion = 1

// Hooks 在每次 Send/Edit 的预检后改写或拒绝消息，并在平台操作后观察完整结果。
type Hooks interface {
	// BeforeSend 每次改写后立即调用 check；nil 表示保留原 Chain，检查失败即终止。
	BeforeSend(ctx context.Context, op pb.SendOperation, edited string, target *pb.Target, chain *pb.MessageChain, parent *router.Invocation, check func(*pb.MessageChain) *pb.ErrorInfo) (*pb.MessageChain, *pb.ErrorInfo)
	// PrepareAfterSend 在平台副作用前预留观察容量；complete 与 release 共享一次释放所有权。
	PrepareAfterSend(ctx context.Context, source router.Caller, op pb.SendOperation, edited string, target *pb.Target, chain *pb.MessageChain, parent *router.Invocation) (complete func(*pb.SendResult, *pb.ErrorInfo), release func(), err error)
}

// Service 先检查调用方能否访问会话或 Adapter 实例，再转发消息和平台动作。
// 查目录时按 Agent 筛选动作。执行前再检查策略，最终由注册的 Adapter 调用平台。
type Service struct {
	router *router.Router
	// adapterActionPolicies 决定本次目录查询向 Agent 显示哪些动作。
	adapterActionPolicies func(context.Context, router.Caller, *wire.Inbound, *pb.Target, []*pb.ActionDeclaration) (map[*pb.ActionDeclaration]pb.ToolPolicy, *pb.ErrorInfo)
	// authorizeAdapterAction 在提交动作前读取当前策略。需要确认时，等待原会话中的用户答复。
	authorizeAdapterAction func(context.Context, router.Caller, *wire.Inbound, *pb.Target, *pb.ActionDeclaration, string) *pb.ErrorInfo
	// checkSource 检查调用方能否读取该媒体，以及目标实例能否复用它。
	// 返回经过核实的来源信息，不在这一步发放下载令牌。
	checkSource     func(context.Context, router.Caller, *pb.Target, adapter.Instance, *pb.MediaSource) (*pb.MediaSource, error)
	prepareIncoming func(*pb.MessageChain, router.Caller, *pb.Target, *adapter.Definitions) (*pb.MessageChain, error)
	replyMu         sync.Mutex // 保护根首条标记与 Session 回执关联，不跨配置读取和平台调用持锁。
	resolveReply    func(context.Context, *pb.Target) (settings.Reply, error)
	replyRoots      map[*router.Invocation]struct{}
	replySessions   map[router.Caller]*replySession
	replyDB         *gorm.DB
	requestTimeout  time.Duration
	adapters        *adapter.Registry
	policy          *policy.Policy
	hooks           Hooks // nil 时跳过出站 Hook
	issue           func(context.Context, router.Caller, *pb.Target, *pb.MessageChain) error
	lease           func(context.Context, router.Caller, string, *pb.Target, *pb.MediaSource, time.Time) (*pb.MediaSource, func(), error)
}

// New 创建消息服务；装配处登记发送、描述、预检等入口，
// 通过 SetIncomingChain 和 SetCheckSource 分别绑定查询结果授权及只读来源元数据。
// lease 由媒体 Store 提供，准备平台文件标识或绑定目标 Adapter Session 的只读令牌；
// issue 在媒体租约前签发按钮；nil 仅供无按钮的测试。
// requestTimeout 使用生效配置，在调用没有期限时提供媒体请求预算。
func New(adapters *adapter.Registry, routes *router.Router, p *policy.Policy, lease func(context.Context, router.Caller, string, *pb.Target, *pb.MediaSource, time.Time) (*pb.MediaSource, func(), error), issue func(context.Context, router.Caller, *pb.Target, *pb.MessageChain) error, requestTimeout time.Duration, hooks Hooks) *Service {
	return &Service{adapters: adapters, router: routes, policy: p, lease: lease, issue: issue, requestTimeout: requestTimeout, hooks: hooks}
}

// Send 按载荷、可信目标、消息链和实例绑定依次准入，不自动重试平台发送。
// 拒绝时同时返回 REJECTED 回执与错误，发送后保留 Adapter 返回的二者。
func (s *Service) Send(ctx context.Context, caller router.Caller, in *wire.Inbound) router.ServiceResult {
	ctx, cancel := s.requestContext(ctx, in)
	defer cancel()

	// 1. 接受请求并确认应该发往哪一个会话。不接受出站 Hook 中发起的发送。
	invocation, _ := router.ParentInvocation(in)
	var defaultTarget *pb.Target
	if invocation != nil {
		defaultTarget = invocation.DefaultTarget
		if invocation.SendForbidden {
			return reject(defaultTarget, pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, "sending is forbidden in outbound hooks")
		}
	}
	request := &pb.SendRequest{}
	if in.Payload.Encoding != pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF || in.Payload.SchemaID != validate.SchemaID(request) || in.Payload.SchemaVersion != schemaVersion {
		return reject(defaultTarget, pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "expected SendRequest protobuf schema version 1")
	}
	if err := proto.Unmarshal(in.Payload.Bytes, request); err != nil {
		return reject(defaultTarget, pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "invalid SendRequest protobuf: "+err.Error())
	}
	clearMarkdownOrigins(request.Chain)

	// 检查调用方能否向选定会话发消息。拒绝时不要在回执中泄露补出的账号和实例。
	target := request.To
	if target == nil {
		target = defaultTarget
	} else {
		completed, completionError := s.adapters.Complete(target)
		if completionError != nil {
			return response(&pb.SendResult{Status: pb.SendStatus_SEND_STATUS_REJECTED, Target: target}, completionError)
		}
		target = completed
	}
	if target == nil {
		return reject(nil, pb.ErrorCode_ERROR_CODE_NO_DEFAULT_TARGET, "no default target")
	}
	if (request.ReplyConfig || request.ForwardConfig || request.Mention || request.Quote) && !proto.Equal(target, defaultTarget) {
		return reject(request.To, pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "mention, quote and reply configuration require the default target")
	}
	if request.ForwardThreshold < 0 {
		return reject(request.To, pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "forward threshold must not be negative")
	}
	if sendError := s.policy.CheckSend(ctx, caller.PluginID, invocation, target); sendError != nil {
		// 准入拒绝只回传调用方已知的目标，避免带出补齐的实例身份。
		rejectedTarget := request.To
		if rejectedTarget == nil {
			rejectedTarget = defaultTarget
		}
		return response(&pb.SendResult{Status: pb.SendStatus_SEND_STATUS_REJECTED, Target: rejectedTarget}, sendError)
	}

	// 配置文件命令仍需向原会话回执，其他在途输出按目标的最新开关判断。
	if !invocation.ProfileReply() || !proto.Equal(target, defaultTarget) {
		if failure := s.router.CheckAgentAccess(ctx, caller.PluginID, target); failure != nil {
			return response(&pb.SendResult{Status: pb.SendStatus_SEND_STATUS_REJECTED, Target: target}, failure)
		}
	}

	// 2. 在已选定的 Adapter 上准备可发送的回复。先检查原始消息；添加引用等回复内容后再检查一遍。
	instance, ok := s.adapters.Resolve(ctx, target.GetAdapterInstanceId())
	if !ok {
		return reject(target, pb.ErrorCode_ERROR_CODE_UNAVAILABLE, "adapter instance is unavailable")
	}
	if target.GetAdapterId() != instance.AdapterID() || target.GetAccountId() != instance.AccountID() {
		return reject(target, pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "target adapter or account does not match instance")
	}
	if safe := s.checkChain(ctx, request.Chain, target, instance); safe != nil {
		return response(&pb.SendResult{Status: pb.SendStatus_SEND_STATUS_REJECTED, Target: target}, safe)
	}

	chain, decoration, session, replyIndexes, err := s.prepareReply(ctx, caller, invocation, target, instance, request)
	if err != nil {
		return rejectError(target, err)
	}
	request.Chain = chain
	if request.KeepSegmentIndexes && replyIndexes == nil {
		replyIndexes = newReplySources(chain)
	}
	if safe := s.checkChain(ctx, request.Chain, target, instance); safe != nil {
		return response(&pb.SendResult{Status: pb.SendStatus_SEND_STATUS_REJECTED, Target: target}, safe)
	}

	// 3. 允许 Hook 修改已准备好的回复，但要求改写后的消息仍能在目标发送。
	if s.hooks != nil {
		var safe *pb.ErrorInfo
		replyIndexes, safe = s.rewriteBeforeSend(ctx, caller, target, instance, request, invocation, replyIndexes)
		if safe != nil {
			return response(&pb.SendResult{Status: pb.SendStatus_SEND_STATUS_REJECTED, Target: target}, safe)
		}
	}

	// 4. 核对最终消息和资源权限，再签发发送所需的资源。检查不通过就不签发。
	if safe := s.checkSendResources(ctx, caller, target, instance, request); safe != nil {
		return response(&pb.SendResult{Status: pb.SendStatus_SEND_STATUS_REJECTED, Target: target}, safe)
	}
	if err := ctx.Err(); err != nil {
		return rejectError(target, err)
	}
	if err := s.issueResources(ctx, caller, target, instance, request.Chain); err != nil {
		return rejectError(target, err)
	}

	// 用同一次请求的期限准备媒体，结束时统一归还已取得的租约。
	release, err := s.leaseResources(ctx, caller, target, instance, request.Chain)
	defer release()
	if err != nil {
		return rejectError(target, err)
	}

	// 5. 发送前为观察发送结果预留容量。
	// 准备失败或请求已经结束时，不调用平台。
	observedChain, err := markdown.RichChain(request.Chain)
	if err != nil {
		return rejectError(target, err)
	}
	var complete func(*pb.SendResult, *pb.ErrorInfo)
	if s.hooks != nil {
		var release func()
		var err error
		complete, release, err = s.hooks.PrepareAfterSend(ctx, caller, pb.SendOperation_SEND_OPERATION_SEND, "", target, observedChain, invocation)
		if err != nil {
			return rejectError(target, err)
		}
		defer release()
	}
	if err := ctx.Err(); err != nil {
		return rejectError(target, err)
	}

	// 6. 调用平台一次。把平台原回执交给观察方和回复记账，哪怕它同时带有错误。
	started := time.Now()
	result, sendError := instance.Send(ctx, target, request.Chain)
	if complete != nil {
		complete(result, sendError)
	}
	if invocation != nil {
		invocation.RecordDelivery(result)
	}
	s.router.ObserveReply(ctx, caller.PluginID, invocation, "send", target, observedChain, result, sendError, time.Since(started))
	if err := s.rememberReply(caller, session, target, observedChain, result, decoration); err != nil {
		slog.Error(fmt.Sprintf("The platform send completed, but saving its reply decoration failed: %v", err), "error", err)
		if sendError == nil {
			sendError = &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_INTERNAL, SafeMessage: "platform send completed; save reply decoration: " + err.Error()}
		} else {
			sendError = proto.CloneOf(sendError)
			sendError.SafeMessage += "; save reply decoration: " + err.Error()
		}
	}

	// 7. 按调用方原片段索引整理回执。此时平台调用已经结束，回执处理失败也不能重发。
	mapped, err := replyIndexes.result(result)
	if err != nil {
		if sendError == nil {
			sendError = &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_INTERNAL, SafeMessage: err.Error()}
		} else {
			sendError = proto.CloneOf(sendError)
			sendError.SafeMessage += "; " + err.Error()
		}
	}
	return router.ServiceResult{Response: response(mapped, sendError).Response, Receipt: result}
}

// checkSendResources 核对最终链的格式和资源权限，以授权链替换 request.Chain 后完成组合预检。
func (s *Service) checkSendResources(ctx context.Context, caller router.Caller, target *pb.Target, instance adapter.Instance, request *pb.SendRequest) *pb.ErrorInfo {
	if safe := s.validateResources(ctx, target, instance, request.Chain); safe != nil {
		return safe
	}
	authorized, needsPreparation, safe := s.authorizeResources(ctx, caller, target, instance, request.Chain)
	if safe != nil {
		return safe
	}
	request.Chain = authorized
	return s.checkPreparation(ctx, instance, target, request.Chain, needsPreparation)
}

// rewriteBeforeSend 校验逐个 Hook 的改写，成功后以返回链更新 request.Chain。
// 普通发送的整链改写会清除片段来源映射，严格回执请求遇到非等值链则返回错误。
func (s *Service) rewriteBeforeSend(ctx context.Context, caller router.Caller, target *pb.Target, instance adapter.Instance, request *pb.SendRequest, invocation *router.Invocation, replyIndexes replySources) (replySources, *pb.ErrorInfo) {
	// 1. 保留比对依据：上一条有效消息用于还原 Markdown 来源，原消息用于核对严格回执。
	var beforeHook *pb.MessageChain
	if replyIndexes != nil {
		beforeHook = proto.CloneOf(request.Chain)
	}
	previousHook := proto.CloneOf(request.Chain)

	// 2. 让 Hook 逐次改写，只有本次改写仍符合目标的发送规则，才交给下一个 Hook。
	// 严格回执还要求消息内容保持等价，否则不能承诺原片段索引仍然有效。
	check := func(chain *pb.MessageChain) *pb.ErrorInfo {
		if safe := s.completeReferences(instance, chain, target); safe != nil {
			return safe
		}

		restoreEquivalentMarkdownOrigins(previousHook, chain)
		if safe := s.checkRenderedChain(ctx, chain, target, instance); safe != nil {
			return safe
		}

		// SDK 往返会省略引用账号等可补齐字段；逐 Hook 归一化后比较，首次真实改链就拒绝。
		if request.KeepSegmentIndexes && !proto.Equal(beforeHook, chain) {
			return &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, SafeMessage: "rich receipt attribution unavailable after BeforeSend rewrite"}
		}
		if safe := s.checkFormatPolicies(ctx, instance, chain, target); safe != nil {
			return safe
		}
		authorized, needed, safe := s.authorizeResources(ctx, caller, target, instance, chain)
		if safe != nil {
			return safe
		}
		if safe := s.checkPreparation(ctx, instance, target, authorized, needed); safe != nil {
			return safe
		}

		previousHook = proto.CloneOf(chain)
		return nil
	}
	chain, safe := s.hooks.BeforeSend(ctx, pb.SendOperation_SEND_OPERATION_SEND, "", target, request.Chain, invocation, check)
	if safe != nil {
		return replyIndexes, safe
	}

	// 3. 全部改写通过后才替换请求消息。
	// 普通改写如果改变了消息内容，就放弃旧索引映射。
	if chain != nil {
		if replyIndexes != nil && !proto.Equal(beforeHook, chain) {
			replyIndexes = nil
		}
		request.Chain = chain
	}

	return replyIndexes, nil
}

// checkChain 补齐 chain 中的引用目标并替换 Markdown 渲染片段，再检查完整结构。
// 错误时可能已补齐前面的引用或替换渲染片段；其余片段内容和媒体来源保持原值。
func (s *Service) checkChain(ctx context.Context, chain *pb.MessageChain, target *pb.Target, instance adapter.Instance) *pb.ErrorInfo {
	if safe := s.completeReferences(instance, chain, target); safe != nil {
		return safe
	}

	return s.checkRenderedChain(ctx, chain, target, instance)
}

// checkRenderedChain 替换 chain 的标准 Markdown 片段并检查结构；引用须已按 target 归一化。
// 扩展内的原生链以渲染视图校验，JSON 保留显式 Markdown；失败时保留此前完成的变换。
func (s *Service) checkRenderedChain(ctx context.Context, chain *pb.MessageChain, target *pb.Target, instance adapter.Instance) *pb.ErrorInfo {
	// 1. 将顶层 Markdown 渲染成实际消息，让后续校验和 Hook 针对同一份内容。
	rendered, safe := s.renderMarkdown(ctx, chain, instance)
	if safe != nil {
		return safe
	}
	if rendered != chain {
		chain.Segments = rendered.Segments
	}

	// 2. 检查顶层与所有嵌套内容。嵌套 JSON 只检查其渲染结果，不覆盖原始内容。
	err := s.walkResources(instance, chain, target, adapter.ResourceVisitor{
		Chain: func(current *pb.MessageChain, _ *pb.Target) error {
			if current != chain {
				rendered, safe := s.renderMarkdown(ctx, current, instance)
				if safe != nil {
					return resourceError(safe)
				}
				current = rendered
			}
			if err := validate.Chain(current); err != nil {
				return err
			}
			return resourceError(checkExtensions(instance, current))
		},
		Media: func(source *pb.MediaSource) error {
			return validate.Chain(&pb.MessageChain{Segments: []*pb.Segment{{Data: &pb.Segment_Image{Image: &pb.ImageSegment{Source: source}}}}})
		},
		Reference: s.checkReference,
		Buttons: func(buttons *pb.ButtonsSegment) error {
			return validate.Chain(resourceChain(&pb.Segment{Data: &pb.Segment_Buttons{Buttons: buttons}}))
		},
	})
	if err != nil {
		return resourceValidationError(err)
	}
	return nil
}

// completeReferences 按 target 递归补齐 chain 中引用的 Target；错误时保留已补齐的前序引用。
func (s *Service) completeReferences(instance adapter.Instance, chain *pb.MessageChain, target *pb.Target) *pb.ErrorInfo {
	err := s.walkResources(instance, chain, target, adapter.ResourceVisitor{Reference: func(reference *pb.ReferenceSegment, enclosing *pb.Target) error {
		if reference.GetTarget() == nil {
			return nil
		}
		completed, safe := s.adapters.Complete(reference.Target)
		if safe != nil {
			return resourceError(safe)
		}
		reference.Target = completed
		return nil
	}})
	if err != nil {
		return resourceValidationError(err)
	}
	return nil
}

// rejectError 将错误转换为包含拒绝回执的响应，保留原协议错误或取消、期限语义。
func rejectError(target *pb.Target, err error) router.ServiceResult {
	var call *wire.CallError
	if errors.As(err, &call) {
		return response(&pb.SendResult{Status: pb.SendStatus_SEND_STATUS_REJECTED, Target: target}, call.ErrorInfo)
	}
	code := pb.ErrorCode_ERROR_CODE_INTERNAL
	if errors.Is(err, context.Canceled) {
		code = pb.ErrorCode_ERROR_CODE_CANCELLED
	} else if errors.Is(err, context.DeadlineExceeded) {
		code = pb.ErrorCode_ERROR_CODE_DEADLINE_EXCEEDED
	}
	return reject(target, code, err.Error())
}

// reject 用已知目标和指定错误构造拒绝回执。
func reject(target *pb.Target, code pb.ErrorCode, message string) router.ServiceResult {
	return response(&pb.SendResult{Status: pb.SendStatus_SEND_STATUS_REJECTED, Target: target}, &pb.ErrorInfo{Code: code, SafeMessage: message})
}

// response 按发送服务契约编码回执并同时保留平台错误。
func response(result *pb.SendResult, sendError *pb.ErrorInfo) router.ServiceResult {
	out := wire.Response{Err: sendError}
	if result == nil {
		return router.ServiceResult{Response: out}
	}
	encoded, err := proto.Marshal(result)
	if err != nil {
		return router.ServiceResult{Response: wire.Response{Err: &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_INTERNAL, SafeMessage: "encode SendResult: " + err.Error()}}}
	}
	out.Payload = wire.Payload{Encoding: pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF, SchemaID: validate.SchemaID(result), SchemaVersion: schemaVersion, Bytes: encoded}
	return router.ServiceResult{Response: out}
}

// requestContext 统一媒体与普通 Send/Edit 的请求预算，显式期限取最早值。
func (s *Service) requestContext(ctx context.Context, in *wire.Inbound) (context.Context, context.CancelFunc) {
	deadline := in.Deadline
	if parent, ok := ctx.Deadline(); ok && (deadline.IsZero() || parent.Before(deadline)) {
		deadline = parent
	}
	if deadline.IsZero() {
		deadline = time.Now().Add(s.requestTimeout)
	}
	return context.WithDeadline(ctx, deadline)
}
