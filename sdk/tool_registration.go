package sdk

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
	"github.com/AlonaBot/AlonaBot/sdk/tool"
)

// Tool starts registering a tool. Handle infers the input and output types.
//
// Expose your read-only lookup as a tool.
//
//	p.Tool(tool.Descriptor{
//		Name: "lookup_ticket", Description: "Look up a support ticket", Effect: tool.ReadOnly,
//	}).Handle(lookupTicket)
//
// Declare a write tool with confirmation as its default policy.
//
//	p.Tool(tool.Descriptor{
//		Name: "close_ticket", Description: "Close a support ticket", Effect: tool.Write,
//		DefaultPolicy: tool.DefaultConfirm, Permission: permission.ChatAdmin,
//	}).Handle(closeTicket)
//
// The description must contain 1 to 1024 bytes.
//
// See [Register an AI tool].
//
// [Register an AI tool]: https://alonabot.github.io/en/docs/advanced/services#register-an-ai-tool
func (p *Plugin) Tool(descriptor tool.Descriptor) *toolBuilder {
	return registerTool(&p.scope, descriptor)
}

// Tool starts registering a tool. Handle infers the input and output types.
//
//	sub.Tool(tool.Descriptor{Name: "lookup", Description: "Look up a record"}).Handle(lookup)
//
// The description must contain 1 to 1024 bytes.
//
// See [Plugin.Tool] for more examples.
func (s *SubPlugin) Tool(descriptor tool.Descriptor) *toolBuilder {
	return registerTool(&s.scope, descriptor)
}

// toolBuilder keeps a copied descriptor and the binder supplied by Handle.
type toolBuilder struct {
	scope      *pluginScope
	descriptor tool.Descriptor
	handles    int
	prepare    func(map[string][]byte) (toolRoute, error)
}

// registerTool reserves the tool's position in the shared registration order.
func registerTool(scope *pluginScope, descriptor tool.Descriptor) *toolBuilder {
	scope.plugin.checkRegistration()
	descriptor.Allowlist = slices.Clone(descriptor.Allowlist)
	b := &toolBuilder{scope: scope, descriptor: descriptor}
	scope.plugin.tools = append(scope.plugin.tools, toolDeclaration{Name: descriptor.Name, Prepare: b.collect})
	return b
}

// collect checks the callback count before resolving the tool's schemas.
func (b *toolBuilder) collect(schemas map[string][]byte) (toolRoute, error) {
	if b.handles == 0 {
		return toolRoute{}, errcode.InvalidArgument.New("tool handler is nil")
	}
	if b.handles != 1 {
		return toolRoute{}, errcode.InvalidArgument.New("tool requires exactly one Handle")
	}
	return b.prepare(schemas)
}

// Handle binds the tool callback and infers both JSON types from its signature.
//
//	p.Tool(tool.Descriptor{Name: "lookup", Description: "Look up a record"}).Handle(lookup)
//
// The input must encode an object. Run checks the callback and schemas at startup.
func (b *toolBuilder) Handle[In, Out any](handler func(*ToolContext, In) (Out, error)) {
	b.scope.plugin.checkRegistration()
	b.handles++
	d := b.descriptor
	permissions := d.Permission.Names()
	b.prepare = func(schemas map[string][]byte) (toolRoute, error) {
		if handler == nil {
			return toolRoute{}, errcode.InvalidArgument.New("tool handler is nil")
		}
		if d.Effect < tool.Unspecified || d.Effect > tool.Destructive {
			return toolRoute{}, errcode.InvalidArgument.Errorf("unknown tool effect %d", d.Effect)
		}
		return prepareTool(schemas, b.scope.plugin.binding.Entry, b.scope.subID, toolSpec(d), permissions, handler)
	}
}

// toolSpec maps SDK defaults and the validated effect to wire fields.
func toolSpec(d tool.Descriptor) *pb.ToolSpec {
	spec := &pb.ToolSpec{
		Name: d.Name, Description: d.Description, AllowlistPluginIds: d.Allowlist, Reentrant: d.Reentrant, Effect: pb.ToolEffect(d.Effect),
	}
	switch d.DefaultPolicy {
	case tool.DefaultAllow:
		spec.DefaultPolicy = pb.ToolPolicy_TOOL_POLICY_ALLOW
	case tool.DefaultConfirm:
		spec.DefaultPolicy = pb.ToolPolicy_TOOL_POLICY_CONFIRM
	}
	switch d.Access {
	case tool.AccessPrivate:
		spec.Access = pb.ToolAccess_TOOL_ACCESS_PRIVATE
	case tool.AccessAllowlist:
		spec.Access = pb.ToolAccess_TOOL_ACCESS_ALLOWLIST
	case tool.AccessPublic:
		spec.Access = pb.ToolAccess_TOOL_ACCESS_PUBLIC
	}
	return spec
}

// prepareTool binds input, output and callback to the plugin's generated schemas.
// On success it sets spec.InputSchemaJson and leaves the other fields intact.
func prepareTool[In, Out any](schemas map[string][]byte, entry, subID string, spec *pb.ToolSpec, permissions []string, handler func(*ToolContext, In) (Out, error)) (toolRoute, error) {
	// 1. Resolve validators for the generated input and output contract.
	inputID, inputVersion, err := registry.JSONType[In]()
	if err != nil {
		return toolRoute{}, err
	}
	if err := registry.CheckToolJSONFields[In](); err != nil {
		return toolRoute{}, fmt.Errorf("%w: %w", errcode.InvalidArgument.New("invalid tool input fields"), err)
	}
	outputID, outputVersion, err := registry.JSONType[Out]()
	if err != nil {
		return toolRoute{}, err
	}
	inputID = registry.SchemaID(schemas, entry, inputID)
	outputID = registry.SchemaID(schemas, entry, outputID)
	inputSchema, err := registry.ResolveSchema(schemas, inputID)
	if err != nil {
		return toolRoute{}, err
	}
	outputSchema, err := registry.ResolveSchema(schemas, outputID)
	if err != nil {
		return toolRoute{}, err
	}

	// 2. Publish the input schema and limit the parent call to the callback lifetime.
	spec.InputSchemaJson = string(schemas[inputID])
	route := &pb.RouteDescriptor{
		RouteId: validate.ToolRoutePrefix + spec.GetName(), Kind: pb.RouteKind_ROUTE_KIND_TOOL, DefaultEnabled: true,
		InputSchemaId: inputID, InputSchemaVersion: inputVersion, OutputSchemaId: outputID, OutputSchemaVersion: outputVersion,
		RequiredPermissions: permissions, Spec: &pb.RouteDescriptor_Tool{Tool: spec},
	}
	return toolRoute{SubID: subID, Descriptor: route, Invoke: func(toolContext *ToolContext, arguments []byte, finish func()) ([]byte, error) {
		var input In
		if err := registry.DecodeToolJSON(inputSchema, arguments, &input); err != nil {
			return nil, fmt.Errorf("%w: %w", errcode.InvalidArgument.New("invalid tool arguments"), err)
		}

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
