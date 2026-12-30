package tool

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/internal/convert"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
	"github.com/AlonaBot/AlonaBot/sdk/message"
	"google.golang.org/protobuf/proto"
)

// Effect describes the operation's possible side effects. Zero means unspecified.
type Effect int

const (
	// Unspecified leaves the effect undeclared.
	Unspecified Effect = iota
	// ReadOnly declares that the tool only reads data.
	ReadOnly
	// Write declares that the tool writes data.
	Write
	// Destructive declares that the tool may remove or destroy data.
	Destructive
)

// Policy describes the effective policy for an operation.
type Policy string

const (
	// PolicyAllow permits direct execution.
	PolicyAllow Policy = "allow"
	// PolicyConfirm requires approval from the user or an authorized Agent.
	PolicyConfirm Policy = "confirm"
	// PolicyDeny rejects the operation.
	PolicyDeny Policy = "deny"
)

// OperationSpec declares a dynamic operation governed by Core policy.
type OperationSpec struct {
	Name          string
	Description   string
	DefaultPolicy Default // The default policy is DefaultAllow when omitted.
	Effect        Effect
}

// Info describes a tool listed by Core.
type Info struct {
	Name, Description string
	InputSchema       json.RawMessage // Raw JSON input schema.
	Policy            Policy
	Effect            Effect
	AlwaysVisible     bool // Show the full definition to the model now; false defers it for this call.
}

// List returns the tools visible to the caller, sorted by full name.
//
//	tools, err := tool.List(ctx)
//
// Pass the active handler context to use its profile. Core excludes tools
// hidden by access rules or a deny policy. A session that is not ready
// returns [errcode.FailedPrecondition].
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
		tools = append(tools, Info{Name: entry.GetName(), Description: entry.GetDescription(), InputSchema: json.RawMessage(entry.GetInputSchemaJson()), Policy: policy, Effect: Effect(entry.GetEffect()), AlwaysVisible: entry.GetAlwaysVisible()})
	}
	return tools, nil
}

// Result holds a tool's output and the messages sent while it ran.
type Result struct {
	// Content is the tool's JSON result. It is empty if the tool returned no valid result.
	Content json.RawMessage
	// Deliveries holds one platform receipt for each send the tool or a nested tool
	// completed before the tool returned, in no particular order. It covers every chat
	// and includes rejected and unknown outcomes, so check Session and Status.
	// Segment indexes refer to the chain passed to the adapter.
	Deliveries []*message.SendResult
	// Terminate reports a successful tool's request to end the turn. Invoke leaves that decision to the caller.
	Terminate bool
}

// Invoke calls a tool by full name with a JSON object as arguments.
//
// Call a known tool with a JSON object and read its raw result.
//
//	result, err := tool.Invoke(ctx, "weather/lookup", json.RawMessage(`{"city":"Tokyo"}`))
//	if err != nil {
//		return err
//	}
//	return c.Reply(string(result.Content))
//
// Encode arguments constructed from handler input.
//
//	args, err := json.Marshal(map[string]string{"city": city})
//	if err != nil {
//		return err
//	}
//	result, err := tool.Invoke(ctx, "weather/lookup", args)
//	if err != nil {
//		return err
//	}
//	return c.Reply(string(result.Content))
//
// Pass an active handler context. An absent or expired parent returns
// [errcode.FailedPrecondition]. Core returns [errcode.NotFound] for an
// unknown tool or one hidden from the calling plugin, and
// [errcode.PermissionDenied] for insufficient actor permissions or a deny
// policy. Invalid arguments return [errcode.InvalidArgument].
// A confirm policy uses the parent invocation's trusted actor and default
// chat. A user's denial also returns [errcode.PermissionDenied].
// The return value preserves any raw result and delivery receipts returned with
// an error. Send methods on the context of the tool, or of a tool it calls in
// turn, produce receipts. Package-level sends from sdk/send start independent
// calls and do not. Neither do edits, platform actions or sends completed after
// the tool returns. If ctx ends before Core responds, Deliveries is empty even
// if the tool sent a message.
//
// Check whether the tool already posted to the current chat.
//
//	result, err := tool.Invoke(ctx, "weather/chart", args)
//	for _, delivery := range result.Deliveries {
//		arrived := delivery.Status == message.SendAccepted || delivery.Status == message.SendPartial
//		if arrived && delivery.Session == c.Session() {
//			return err
//		}
//	}
//
// See [Call tools from a plugin].
//
// [Call tools from a plugin]: https://alonabot.github.io/en/docs/advanced/tools#call-tools-from-a-plugin
func Invoke(ctx context.Context, name string, arguments json.RawMessage) (Result, error) {
	return InvokeApproved(ctx, name, arguments, "")
}

// InvokeApproved submits one Agent model approval with the exact tool invocation.
// An empty model uses normal confirmation. Core verifies the Agent identity and policy.
//
//	result, err := tool.InvokeApproved(ctx, name, arguments, model)
//
// See [Call tools from a plugin].
//
// [Call tools from a plugin]: https://alonabot.github.io/en/docs/advanced/tools#call-tools-from-a-plugin
func InvokeApproved(ctx context.Context, name string, arguments json.RawMessage, model string) (Result, error) {
	response := &pb.ToolInvokeResponse{}
	err := callTool(ctx, wire.ServiceToolInvoke, &pb.ToolInvokeRequest{Name: name, ArgumentsJson: string(arguments), ApprovedByModel: model}, response)
	result := Result{Content: json.RawMessage(response.GetContent()), Terminate: response.GetTerminate()}
	for _, delivery := range response.GetDeliveries() {
		result.Deliveries = append(result.Deliveries, convert.SendResultFromProto(delivery))
	}
	return result, err
}

// Authorize permits an operation according to the current policy.
//
//	err := tool.Authorize(c, "mcp/files/write", "Write example.txt", tool.Write)
//
// An allow policy returns nil. A confirm policy prompts the parent invocation's
// user. A deny policy returns [errcode.PermissionDenied]. The argument and
// parent invocation rules are in the package's Operation approval section.
func Authorize(ctx context.Context, operation, summary string, effect Effect) error {
	return AuthorizeApproved(ctx, operation, summary, effect, "")
}

// AuthorizeApproved submits one Agent model approval for a managed operation.
// An empty model uses normal confirmation. Explicit user confirmation stays separate.
//
//	err := tool.AuthorizeApproved(ctx, operation, summary, effect, model)
//
// See [Require interactive confirmation].
//
// [Require interactive confirmation]: https://alonabot.github.io/en/docs/advanced/tools#require-interactive-confirmation
func AuthorizeApproved(ctx context.Context, operation, summary string, effect Effect, model string) error {
	if effect < Unspecified || effect > Destructive {
		return errcode.InvalidArgument.Errorf("unknown tool effect %d", effect)
	}
	return callTool(ctx, wire.ServiceToolConfirm, &pb.ToolConfirmRequest{Operation: operation, Summary: summary, Effect: pb.ToolEffect(effect), ApprovedByModel: model}, &pb.ToolConfirmResponse{})
}

// RequireConfirmation asks the current user for approval even when the operation is allowed.
//
// Request approval before your handler performs a write.
//
//	if err := tool.RequireConfirmation(c, "reports/publish", "Publish the monthly report", tool.Write); err != nil {
//		return err
//	}
//	return publishReport(c)
//
// A deny policy returns [errcode.PermissionDenied] before prompting. The prompt
// also runs for operations not yet declared through [SyncOperations]. Before
// reading a local file that needs approval, put its full path and target in
// summary. The argument and parent invocation rules are in the package's
// Operation approval section.
//
// See [Require interactive confirmation].
//
// [Require interactive confirmation]: https://alonabot.github.io/en/docs/advanced/tools#require-interactive-confirmation
func RequireConfirmation(ctx context.Context, operation, summary string, effect Effect) error {
	if effect < Unspecified || effect > Destructive {
		return errcode.InvalidArgument.Errorf("unknown tool effect %d", effect)
	}
	return callTool(ctx, wire.ServiceToolConfirm, &pb.ToolConfirmRequest{Operation: operation, Summary: summary, Effect: pb.ToolEffect(effect), RequireConfirmation: true}, &pb.ToolConfirmResponse{})
}

// SyncOperations replaces the current component session's operation declarations.
//
//	err := tool.SyncOperations(ctx, []tool.OperationSpec{
//		{Name: "delete_file", DefaultPolicy: tool.DefaultConfirm, Effect: tool.Destructive},
//	})
//
// Call it from OnActivated and pass the complete list again whenever the
// catalog changes at run time. Until an operation is declared, Core treats it
// as allowed unless an override exists.
//
// Pass nil or an empty list to withdraw all declarations. Core clears
// observations for names in the previous or new declarations. It retains
// other observed operations and saved policy overrides. An empty or duplicate
// name, invalid default policy, or invalid effect returns [errcode.InvalidArgument].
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
			Description:   op.Description,
			DefaultPolicy: defaultPolicy,
			Effect:        pb.ToolEffect(op.Effect),
		})
	}

	// 2. Replace the current session's declarations in one request.
	_, err := registry.Proto[*pb.ToolSyncOperationsRequest, *pb.ToolSyncOperationsResponse](wire.ServiceToolSyncOperations).Call(ctx, request)
	return err
}

// OperationPolicies returns the effective policy for each operation known to Core for this component.
//
//	policies, err := tool.OperationPolicies(ctx)
//
// Core uses the active call's profile or the default profile for background
// work. The map includes denied operations and is keyed by operation name.
// An agent turn reads it to drop [PolicyDeny] entries from the model's tool
// catalog and still calls [Authorize] before running an operation.
func OperationPolicies(ctx context.Context) (map[string]Policy, error) {
	// 1. Query Core with the active parent, if any, so it can select the profile.
	result, err := registry.Proto[*pb.ToolOperationPoliciesRequest, *pb.ToolOperationPoliciesResponse](wire.ServiceToolOperationPolicies).Call(ctx, &pb.ToolOperationPoliciesRequest{})
	if err != nil {
		return nil, err
	}

	// 2. Keep denied entries so the caller can filter its operation catalog.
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

// callTool calls a tool service under an active parent and retains any valid payload returned with an error.
func callTool(ctx context.Context, target string, request, result proto.Message) error {
	// 1. Require an active parent before preparing the tool request.
	parent, active := registry.Parent(ctx)
	if !active {
		return errcode.FailedPrecondition.New("tool operation requires an active handler context")
	}
	session, err := registry.WireSession(ctx)
	if err != nil {
		return err
	}
	encoded, err := proto.Marshal(request)
	if err != nil {
		return errcode.InvalidArgument.New("encode tool request: " + err.Error())
	}

	// 2. Carry the parent identity and context deadline through the confirmation wait.
	deadline, _ := ctx.Deadline()
	response, callError := session.Call(ctx, wire.Request{Target: target, ParentCallID: parent.CallID, TraceID: parent.TraceID, Deadline: deadline,
		Payload: wire.Payload{Encoding: pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF, SchemaID: validate.SchemaID(request), SchemaVersion: registry.SchemaVersion, Bytes: encoded}})
	var publicError error
	if callError != nil {
		info := callError.(*wire.CallError).ErrorInfo
		publicError = &errcode.Error{Code: errcode.Code(validate.PublicCode(info.GetCode())), Message: info.GetSafeMessage()}
	}

	// 3. Decode any payload while preserving the error returned with it.
	if callError == nil || response.Payload.SchemaID != "" {
		if err := registry.Decode(response.Payload, result); err != nil {
			return errors.Join(publicError, errcode.Internal.New(err.Error()))
		}
	}
	return publicError
}
