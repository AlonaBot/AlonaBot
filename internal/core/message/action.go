package message

import (
	"context"
	"strings"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/adapter"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"google.golang.org/protobuf/proto"
)

// Action 用可信 caller 与 in 的父调用执行一个版本化平台动作，不自动重试。
// 目标缺失、实例代次变化、参数不符或当前策略拒绝时在调用平台前返回安全错误。
// 声明范围决定传给 Adapter 的目标形状，不免除调用方选择该会话或账号时的准入检查。
// wire.ServiceAction 的回执保留平台原始 JSON，部分结果可与安全错误同时返回。
func (s *Service) Action(ctx context.Context, caller router.Caller, in *wire.Inbound) wire.Response {
	// 1. 在协议边界核对载荷与互斥目标字段，动作完整名决定所属 Adapter。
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

	// 2. 显式会话先核对发信准入；没有会话时先准入账号实例。
	// 即使最终执行的是账号动作，也不能把未经授权的会话当成定位实例的入口。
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

	// 3. 固定实例代次、核对账号与声明；按动作的真实范围解析默认目标。
	// SDK 回传的发现代次只用于防止旧目录调用新实例，不作为执行授权。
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
	scope, safe := executor.CheckAction(request.Name, request.Version, request.ParamsJson)
	if safe != nil {
		return wire.Response{Err: safe}
	}

	// 只有声明确认为会话动作才从可信父调用取会话；重建目标后仍检查实际账号和会话准入。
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

	// 从显式会话选择账号动作时，新增加的账号准入不能替代前面的会话准入。
	if request.ResolveScope && scope == pb.ActionScope_ACTION_SCOPE_ACCOUNT {
		if safe := s.policy.CheckInstance(ctx, caller.PluginID, invocation, target.AdapterInstanceId); safe != nil {
			return wire.Response{Err: safe}
		}
	}

	// 4. Agent 按实际目标的 Profile 读取策略与确认；普通插件不套用这层工具策略。
	// 保留实际会话 SID 或实例 ID 与原始参数，供确认时展示。
	if s.authorizeAdapterAction != nil {
		if safe := s.authorizeAdapterAction(ctx, caller, in, target, request.Name, request.Version, request.ParamsJson); safe != nil {
			return wire.Response{Err: safe}
		}
	}

	// 5. 确认期间实例可能被替换，实例许可或会话准入也可能被管理员撤销。
	// 复查固定代次与实际目标的权限；不能用刚才的 Agent 确认替代这些检查。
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

	// 6. 只提交一次。账号动作不把用于授权的会话或账号地址转发为平台参数。
	// Adapter 已返回的数据与错误分别编码，避免部分成功被误认为没有结果。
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
