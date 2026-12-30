package message

import (
	"context"
	"strings"

	"github.com/AlonaBot/AlonaBot/contracts/adapterops"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/adapter"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
	"google.golang.org/protobuf/proto"
)

// Action 执行调用方指定名称和版本的平台动作，不自动重试。
// Core 根据 caller 和 in 中记录的原始会话检查权限，不信任请求自报的身份。
// 如果目标、参数或权限检查未通过，不会调用平台。
// 回执保留平台返回的原始 JSON。有部分结果时，即使失败也一并返回。
func (s *Service) Action(ctx context.Context, caller router.Caller, in *wire.Inbound) wire.Response {
	// 1. 接受一个明确的动作版本。目标不能同时用会话和实例来指定。
	reject := func(code pb.ErrorCode, message string) wire.Response {
		return wire.Response{Err: &pb.ErrorInfo{Code: code, SafeMessage: message}}
	}
	if parent, _ := router.ParentInvocation(in); parent != nil && parent.SendForbidden {
		return reject(pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, "platform actions are forbidden in outbound hooks")
	}
	request := &pb.ActionRequest{}
	if in.Payload.Encoding != pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF || in.Payload.SchemaID != validate.SchemaID(request) || in.Payload.SchemaVersion != schemaVersion {
		return reject(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "expected ActionRequest protobuf schema version 1")
	}
	if err := proto.Unmarshal(in.Payload.Bytes, request); err != nil {
		return reject(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "invalid ActionRequest protobuf: "+err.Error())
	}
	if !validate.IsAdapterEventType(request.Name) || request.Version == 0 {
		return reject(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "invalid action name or version")
	}
	if request.To != nil && request.AdapterInstanceId != "" {
		return reject(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "to and adapter_instance_id are mutually exclusive")
	}
	adapterID := request.Name[:strings.LastIndexByte(request.Name, '.')]
	invocation, _ := router.ParentInvocation(in)
	var defaultTarget *pb.Target
	if invocation != nil {
		defaultTarget = invocation.DefaultTarget
	}
	if request.UseDefaultTarget && (request.To != nil || invocation == nil || request.AdapterInstanceId == "") {
		return reject(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "default action target requires a parent invocation and an instance without to")
	}

	// 2. 核对调用方能否使用请求选中的会话或 Adapter 实例。
	// 会话仅用于选出账号也不能跳过会话权限检查。
	var target *pb.Target
	var safe *pb.ErrorInfo
	if request.To != nil {
		target, safe = s.adapters.Complete(request.To)
		if safe == nil {
			safe = s.policy.CheckSend(ctx, caller.PluginID, invocation, target)
		}
	} else {
		target, safe = s.adapters.CompleteAccount(adapterID, request.AdapterInstanceId)
		if safe == nil {
			safe = s.policy.CheckInstance(ctx, caller.PluginID, invocation, target.GetAdapterInstanceId())
		}
	}
	if safe != nil {
		return wire.Response{Err: safe}
	}

	// 3. 固定要执行的实例，再依动作定义确定实际执行目标。
	// SDK 以前查过目录时，检查它查的是不是现在这个实例。
	ctx, instance, ok := s.adapters.Pin(ctx, target.GetAdapterInstanceId())
	if !ok {
		return reject(pb.ErrorCode_ERROR_CODE_UNAVAILABLE, "adapter instance is unavailable")
	}
	if adapterID != instance.AdapterID() || target.GetAdapterId() != instance.AdapterID() || target.GetAccountId() != instance.AccountID() {
		return reject(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "action adapter or target account does not match instance")
	}
	if (request.RegistryEpoch != 0 && request.RegistryEpoch != adapter.PinnedEpoch(ctx)) || (request.ExpectedAccount != "" && request.ExpectedAccount != instance.AccountID()) {
		return reject(pb.ErrorCode_ERROR_CODE_UNAVAILABLE, "adapter account changed since discovery")
	}
	executor, ok := instance.(adapter.ActionExecutor)
	if !ok {
		return reject(pb.ErrorCode_ERROR_CODE_UNSUPPORTED, "adapter instance does not support platform actions")
	}
	action, safe := executor.CheckAction(request.Name, request.Version, request.ParamsJson)
	if safe != nil {
		return wire.Response{Err: safe}
	}
	scope := action.GetScope()

	// 只有会话动作才使用触发本次调用的默认会话。
	// 选定会话后，仍要检查账号是否匹配，以及调用方能否向该会话发消息。
	if request.UseDefaultTarget && scope == pb.ActionScope_ACTION_SCOPE_CHAT {
		if defaultTarget.GetChatId() == "" {
			return reject(pb.ErrorCode_ERROR_CODE_NO_DEFAULT_TARGET, "no default target")
		}
		request.To = proto.CloneOf(defaultTarget)
		if request.To.AdapterInstanceId != target.AdapterInstanceId {
			request.To.AdapterInstanceId = target.AdapterInstanceId
			request.To.AccountId = target.AccountId
		}
		target, safe = s.adapters.Complete(request.To)
		if safe == nil {
			safe = s.policy.CheckSend(ctx, caller.PluginID, invocation, target)
		}
		if safe != nil {
			return wire.Response{Err: safe}
		}
		if target.AdapterId != instance.AdapterID() || target.AccountId != instance.AccountID() {
			return reject(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "action target does not match instance")
		}
	}
	if request.ResolveScope && request.To == nil {
		return reject(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "scope resolution requires an explicit chat")
	}
	if (scope == pb.ActionScope_ACTION_SCOPE_CHAT && request.To == nil) || (scope == pb.ActionScope_ACTION_SCOPE_ACCOUNT && request.To != nil && !request.ResolveScope) {
		return reject(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "action scope does not match target")
	}

	// 如果通过显式会话选择了账号动作，调用方还须有权使用该 Adapter 实例。
	if request.ResolveScope && scope == pb.ActionScope_ACTION_SCOPE_ACCOUNT {
		if safe := s.policy.CheckInstance(ctx, caller.PluginID, invocation, target.AdapterInstanceId); safe != nil {
			return wire.Response{Err: safe}
		}
	}

	// 4. 对 Agent 应用实际目标的策略。需要确认时，向原会话中的用户展示真实目标和原始参数。
	if s.authorizeAdapterAction != nil {
		if safe := s.authorizeAdapterAction(ctx, caller, in, target, action, request.ParamsJson, request.GetApprovedByModel()); safe != nil {
			return wire.Response{Err: safe}
		}
	}
	if !adapterops.AllowsChatType(action, target) {
		return reject(pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, "action is not allowed in this chat type")
	}

	// 5. 等待确认期间，实例和权限可能变化。提交前重新核对实例和目标权限。
	if _, ok := s.adapters.Resolve(ctx, target.AdapterInstanceId); !ok {
		return reject(pb.ErrorCode_ERROR_CODE_UNAVAILABLE, "adapter instance changed during authorization")
	}
	if request.To != nil {
		if safe := s.policy.CheckSend(ctx, caller.PluginID, invocation, target); safe != nil {
			return wire.Response{Err: safe}
		}
	}
	if scope == pb.ActionScope_ACTION_SCOPE_ACCOUNT {
		if safe := s.policy.CheckInstance(ctx, caller.PluginID, invocation, target.AdapterInstanceId); safe != nil {
			return wire.Response{Err: safe}
		}
	}

	// 6. 向已检查的 Adapter 提交一次。账号动作不带会话地址。
	// 如果平台给出了部分结果和错误，两者都返回。
	if scope == pb.ActionScope_ACTION_SCOPE_ACCOUNT {
		target = nil
	}
	result, safe := executor.Action(ctx, target, request.Name, request.Version, request.ParamsJson)
	out := wire.Response{Err: safe}
	if result != "" {
		response := &pb.ActionResponse{ResultJson: result}
		encoded, err := proto.Marshal(response)
		if err != nil {
			return reject(pb.ErrorCode_ERROR_CODE_INTERNAL, "encode ActionResponse: "+err.Error())
		}
		out.Payload = wire.Payload{Encoding: pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF, SchemaID: validate.SchemaID(response), SchemaVersion: schemaVersion, Bytes: encoded}
	}
	return out
}
