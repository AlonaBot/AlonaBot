package tool

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
	"google.golang.org/protobuf/proto"
)

// Effect 提示工具的副作用类别，零值表示未声明。
type Effect int

const (
	// Unspecified 保留未声明类别的状态。
	Unspecified Effect = iota
	// ReadOnly 声明只读取数据。
	ReadOnly
	// Write 声明会写入数据。
	Write
	// Destructive 声明可能破坏或删除数据。
	Destructive
)

// Policy 指定工具的生效调用策略。
type Policy string

const (
	// PolicyAllow 允许直接调用。
	PolicyAllow Policy = "allow"
	// PolicyConfirm 要求用户确认。
	PolicyConfirm Policy = "confirm"
	// PolicyDeny 禁止调用。
	PolicyDeny Policy = "deny"
)

// OperationSpec declares a dynamic operation governed by Core policy.
type OperationSpec struct {
	Name          string
	DefaultPolicy Default // The default policy is DefaultAllow when omitted.
	Effect        Effect
}

// Info 保存 Core 返回的可调用工具描述。
type Info struct {
	Name, Description string
	InputSchema       json.RawMessage // 工具输入 Schema 的原文。
	Policy            Policy
	Effect            Effect
}

// List 读取当前插件可访问且策略允许列出的工具，按完整名称排序。
// Session 尚未就绪或已停止时返回 FAILED_PRECONDITION。
func List(ctx context.Context) ([]Info, error) {
	result, err := registry.Proto[*pb.ToolListRequest, *pb.ToolListResponse](wire.ServiceToolList).Call(ctx, &pb.ToolListRequest{})
	if err != nil {
		return nil, err
	}
	tools := make([]Info, 0, len(result.GetTools()))
	for _, entry := range result.GetTools() {
		var policy Policy
		switch entry.GetPolicy() {
		case pb.ToolPolicy_TOOL_POLICY_ALLOW:
			policy = PolicyAllow
		case pb.ToolPolicy_TOOL_POLICY_CONFIRM:
			policy = PolicyConfirm
		default:
			return nil, &errcode.Error{Code: errcode.Internal, Message: fmt.Sprintf("unexpected tool policy %d for %q", entry.GetPolicy(), entry.GetName())}
		}
		tools = append(tools, Info{Name: entry.GetName(), Description: entry.GetDescription(), InputSchema: json.RawMessage(entry.GetInputSchemaJson()), Policy: policy, Effect: Effect(entry.GetEffect())})
	}
	return tools, nil
}

// Invoke 在 Handler 或其延续调用内执行工具，保留 JSON 参数与结果原文。
// 策略要求确认时等待当前用户决定；调用随父请求结束而取消。
func Invoke(ctx context.Context, name string, arguments json.RawMessage) (json.RawMessage, error) {
	result := &pb.ToolInvokeResponse{}
	err := callTool(ctx, wire.ServiceToolInvoke, &pb.ToolInvokeRequest{Name: name, ArgumentsJson: string(arguments)}, result)
	return json.RawMessage(result.GetResultJson()), err
}

// Authorize permits an operation according to the current policy.
//
//	err := tool.Authorize(c, "mcp/files/write", "Write example.txt", tool.Write)
//
// Allow returns nil, deny returns an error, and confirm asks the current user
// for approval. The call requires an active parent invocation.
func Authorize(ctx context.Context, operation, summary string, effect Effect) error {
	if effect < Unspecified || effect > Destructive {
		return errcode.InvalidArgument.Errorf("unknown tool effect %d", effect)
	}
	return callTool(ctx, wire.ServiceToolConfirm, &pb.ToolConfirmRequest{Operation: operation, Summary: summary, Effect: pb.ToolEffect(effect)}, &pb.ToolConfirmResponse{})
}

// RequireConfirmation asks the current user for approval even when the operation is allowed.
//
//	err := tool.RequireConfirmation(c, "mcp/files/write", "Write example.txt", tool.Write)
//
// A deny policy rejects the operation before asking. The call requires an active parent invocation.
func RequireConfirmation(ctx context.Context, operation, summary string, effect Effect) error {
	if effect < Unspecified || effect > Destructive {
		return errcode.InvalidArgument.Errorf("unknown tool effect %d", effect)
	}
	return callTool(ctx, wire.ServiceToolConfirm, &pb.ToolConfirmRequest{Operation: operation, Summary: summary, Effect: pb.ToolEffect(effect), RequireConfirmation: true}, &pb.ToolConfirmResponse{})
}

// SyncOperations replaces the component operation catalog. Pass an empty list to withdraw it.
//
//	err := tool.SyncOperations(ctx, []tool.OperationSpec{
//		{Name: "delete_file", DefaultPolicy: tool.DefaultConfirm, Effect: tool.Destructive},
//	})
//
// An operation with an invalid name, default policy, or effect returns INVALID_ARGUMENT.
func SyncOperations(ctx context.Context, operations []OperationSpec) error {
	// 1. Validate declarations and map the default policy to its wire value.
	request := &pb.ToolSyncOperationsRequest{Operations: make([]*pb.ToolOperationSpec, 0, len(operations))}
	for _, op := range operations {
		if op.Name == "" {
			return errcode.InvalidArgument.New("operation name is required")
		}
		if op.Effect < Unspecified || op.Effect > Destructive {
			return errcode.InvalidArgument.Errorf("unknown tool effect %d", op.Effect)
		}
		var defaultPolicy pb.ToolPolicy
		switch op.DefaultPolicy {
		case DefaultAllow:
			defaultPolicy = pb.ToolPolicy_TOOL_POLICY_ALLOW
		case DefaultConfirm:
			defaultPolicy = pb.ToolPolicy_TOOL_POLICY_CONFIRM
		default:
			return errcode.InvalidArgument.Errorf("unsupported operation default policy %d", op.DefaultPolicy)
		}
		request.Operations = append(request.Operations, &pb.ToolOperationSpec{
			Name:          op.Name,
			DefaultPolicy: defaultPolicy,
			Effect:        pb.ToolEffect(op.Effect),
		})
	}

	// 2. Submit the full replacement over the current session.
	_, err := registry.Proto[*pb.ToolSyncOperationsRequest, *pb.ToolSyncOperationsResponse](wire.ServiceToolSyncOperations).Call(ctx, request)
	return err
}

// OperationPolicies 查询当前组件已知操作在本次会话配置文件下的生效策略。
func OperationPolicies(ctx context.Context) (map[string]Policy, error) {
	// 1. 保留可信父调用，后台请求使用 Core 的默认配置文件。
	result, err := registry.Proto[*pb.ToolOperationPoliciesRequest, *pb.ToolOperationPoliciesResponse](wire.ServiceToolOperationPolicies).Call(ctx, &pb.ToolOperationPoliciesRequest{})
	if err != nil {
		return nil, err
	}

	// 2. 保留 DENY，供调用方在构建工具目录时过滤。
	policies := make(map[string]Policy, len(result.GetPolicies()))
	for _, entry := range result.GetPolicies() {
		switch entry.GetPolicy() {
		case pb.ToolPolicy_TOOL_POLICY_ALLOW:
			policies[entry.GetName()] = PolicyAllow
		case pb.ToolPolicy_TOOL_POLICY_CONFIRM:
			policies[entry.GetName()] = PolicyConfirm
		case pb.ToolPolicy_TOOL_POLICY_DENY:
			policies[entry.GetName()] = PolicyDeny
		default:
			return nil, &errcode.Error{Code: errcode.Internal, Message: fmt.Sprintf("unexpected operation policy %d for %q", entry.GetPolicy(), entry.GetName())}
		}
	}
	return policies, nil
}

// callTool 绑定活跃父调用并解码工具操作结果；保留同帧返回的调用错误。
func callTool(ctx context.Context, target string, request, result proto.Message) error {
	// 1. 工具操作须关联活跃父调用；后台调用在 SDK 边界直接拒绝。
	parent, active := registry.Parent(ctx)
	if !active {
		return errcode.FailedPrecondition.New("tool operation requires an active handler context")
	}
	session, err := registry.Session(ctx)
	if err != nil {
		return err
	}
	encoded, err := proto.Marshal(request)
	if err != nil {
		return errcode.InvalidArgument.New("encode tool request: " + err.Error())
	}

	// 2. 确认等待使用调用 context 的期限，避免普通请求缺省期限提前结束等待。
	deadline, _ := ctx.Deadline()
	response, callError := session.Call(ctx, wire.Request{Target: target, ParentCallID: parent.CallID, TraceID: parent.TraceID, Deadline: deadline,
		Payload: wire.Payload{Encoding: pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF, SchemaID: validate.SchemaID(request), SchemaVersion: registry.SchemaVersion, Bytes: encoded}})
	var publicError error
	if callError != nil {
		info := callError.(*wire.CallError).ErrorInfo
		publicError = &errcode.Error{Code: errcode.Code(validate.PublicCode(info.GetCode())), Message: info.GetSafeMessage()}
	}

	// 3. 错误可能同时携带工具结果，先解码有效载荷再保留原始业务错误。
	if callError == nil || response.Payload.SchemaID != "" {
		if err := registry.Decode(response.Payload, result); err != nil {
			return errors.Join(publicError, errcode.Internal.New(err.Error()))
		}
	}
	return publicError
}
