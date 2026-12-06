package tool

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/sdk"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
	"github.com/AlonaBot/AlonaBot/sdk/permission"
)

// Tool 绑定工具声明和接收具名 JSON 类型的处理函数。
type Tool[In, Out any] struct {
	Descriptor Descriptor
	Handler    func(*sdk.ToolContext, In) (Out, error)
}

// Descriptor 声明工具的短名、展示信息、缺省策略和调用权限。
type Descriptor struct {
	Name          string
	Description   string
	DefaultPolicy Default
	Effect        Effect
	Access        Access
	Allowlist     []string
	Permission    permission.Permission
	Reentrant     bool
}

// Register 将工具加入插件及其子插件共用的登记表，复制允许名单与权限名并保留子插件作用域。
// 收集时检查声明、Schema 和处理函数，工具重名返回 ALREADY_EXISTS。
func Register[In, Out any](owner sdk.Registrar, declaration Tool[In, Out]) {
	scope := registry.For(owner)
	scope.Check()

	d := declaration.Descriptor
	d.Allowlist = slices.Clone(d.Allowlist)
	permissions := d.Permission.Names()
	handler := declaration.Handler
	*scope.Tools = append(*scope.Tools, registry.ToolDeclaration{Name: d.Name, Prepare: func(schemas map[string][]byte) (registry.Tool, error) {
		if handler == nil {
			return registry.Tool{}, errcode.InvalidArgument.New("tool handler is nil")
		}
		if d.Effect < Unspecified || d.Effect > Destructive {
			return registry.Tool{}, errcode.InvalidArgument.Errorf("unknown tool effect %d", d.Effect)
		}
		return prepareTool(schemas, scope.Entry(), scope.SubID, d.toolSpec(), permissions, handler)
	}})
}

// toolSpec 将已检查的副作用与 SDK 零值映射到协议字段；非法策略或访问值留给注册校验拒绝。
func (d Descriptor) toolSpec() *pb.ToolSpec {
	spec := &pb.ToolSpec{
		Name: d.Name, Description: d.Description, AllowlistPluginIds: d.Allowlist, Reentrant: d.Reentrant, Effect: pb.ToolEffect(d.Effect),
	}
	switch d.DefaultPolicy {
	case DefaultAllow:
		spec.DefaultPolicy = pb.ToolPolicy_TOOL_POLICY_ALLOW
	case DefaultConfirm:
		spec.DefaultPolicy = pb.ToolPolicy_TOOL_POLICY_CONFIRM
	}
	switch d.Access {
	case AccessPrivate:
		spec.Access = pb.ToolAccess_TOOL_ACCESS_PRIVATE
	case AccessAllowlist:
		spec.Access = pb.ToolAccess_TOOL_ACCESS_ALLOWLIST
	case AccessPublic:
		spec.Access = pb.ToolAccess_TOOL_ACCESS_PUBLIC
	}
	return spec
}

// prepareTool 从插件生成资源绑定输入、输出 Schema 和处理函数；失败时不返回可派发路由。
// 成功时设置 spec.InputSchemaJson，保留其他工具描述字段。
func prepareTool[In, Out any](schemas map[string][]byte, entry, subID string, spec *pb.ToolSpec, permissions []string, handler func(*sdk.ToolContext, In) (Out, error)) (registry.Tool, error) {
	// 1. 编译与生成资源一致的输入输出校验器。
	inputID, inputVersion, err := registry.JSONType[In]()
	if err != nil {
		return registry.Tool{}, err
	}
	if err := registry.CheckToolJSONFields[In](); err != nil {
		return registry.Tool{}, fmt.Errorf("%w: %w", errcode.InvalidArgument.New("invalid tool input fields"), err)
	}
	outputID, outputVersion, err := registry.JSONType[Out]()
	if err != nil {
		return registry.Tool{}, err
	}
	inputID = registry.SchemaID(schemas, entry, inputID)
	outputID = registry.SchemaID(schemas, entry, outputID)
	inputSchema, err := registry.ResolveSchema(schemas, inputID)
	if err != nil {
		return registry.Tool{}, err
	}
	outputSchema, err := registry.ResolveSchema(schemas, outputID)
	if err != nil {
		return registry.Tool{}, err
	}

	// 2. 路由携带输入 Schema 原文，派发时只在用户回调期间保留父调用。
	spec.InputSchemaJson = string(schemas[inputID])
	route := &pb.RouteDescriptor{
		RouteId: validate.ToolRoutePrefix + spec.GetName(), Kind: pb.RouteKind_ROUTE_KIND_TOOL, DefaultEnabled: true,
		InputSchemaId: inputID, InputSchemaVersion: inputVersion, OutputSchemaId: outputID, OutputSchemaVersion: outputVersion,
		RequiredPermissions: permissions, Spec: &pb.RouteDescriptor_Tool{Tool: spec},
	}
	return registry.Tool{SubID: subID, Descriptor: route, Invoke: func(ctx context.Context, arguments []byte, finish func()) ([]byte, error) {
		var input In
		if err := registry.DecodeToolJSON(inputSchema, arguments, &input); err != nil {
			return nil, fmt.Errorf("%w: %w", errcode.InvalidArgument.New("invalid tool arguments"), err)
		}

		toolContext := ctx.(*sdk.ToolContext)
		output, handlerErr := func() (Out, error) {
			defer finish()
			return handler(toolContext, input)
		}()
		encoded, err := json.Marshal(output)
		if err != nil {
			return nil, errors.Join(handlerErr, fmt.Errorf("encode tool output: %w", err))
		}
		if err := registry.ValidateJSON(outputSchema, encoded); err != nil {
			toolContext.Logger().Error("tool output schema validation failed", "schema_id", outputID)
			return nil, errors.Join(handlerErr, fmt.Errorf("%w: %w", errcode.Internal.New("invalid tool output"), err))
		}
		return encoded, handlerErr
	}}, nil
}
