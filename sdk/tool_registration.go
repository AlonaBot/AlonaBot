package sdk

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
	"github.com/AlonaBot/AlonaBot/sdk/permission"
	"github.com/AlonaBot/AlonaBot/sdk/tool"
)

// Tool starts registering an AI tool with a component-local name.
//
// Expose your read-only lookup as a tool.
//
//	p.Tool("lookup_ticket").Description("Look up a support ticket").
//		Effect(tool.ReadOnly).Handle(func(c *sdk.ToolContext, query TicketQuery) (TicketStatus, error) {
//			return TicketStatus{}, nil
//		})
//
// Declare a write tool that asks for confirmation and accepts calls from one other plugin.
//
//	p.Tool("close_ticket").Description("Close a support ticket").Effect(tool.Write).
//		DefaultPolicy(tool.DefaultConfirm).Permission(permission.ChatAdmin).
//		Access(tool.AccessAllowlist, "support-ui").Handle(func(c *sdk.ToolContext, req TicketQuery) (TicketStatus, error) {
//			return TicketStatus{}, nil
//		})
//
// Describe an input field with jsonschema and restrict its values with enum.
// The model sees both in the tool definition.
//
//	type EditInput struct {
//		Op string `json:"op" jsonschema:"Operation to perform" enum:"add,patch,remove"`
//	}
//
// Enum entries are comma-separated and trimmed. Each must be a non-empty
// string, integer, floating-point number or boolean matching the field type.
// A value cannot contain a comma. Invalid tags fail schema generation or
// startup inference. Values outside the list are rejected before the handler runs.
//
// Plugins and subplugins share one tool name space. Registration after startup panics.
//
// See [Register an AI tool].
//
// [Register an AI tool]: https://alonabot.github.io/en/docs/advanced/services#register-an-ai-tool
func (p *Plugin) Tool(name string) *toolBuilder {
	return registerTool(&p.scope, name)
}

// Tool starts registering an AI tool with the subplugin's configuration scope.
//
//	sub.Tool("lookup").Description("Look up a record").
//		Handle(func(c *sdk.ToolContext, query TicketQuery) (TicketStatus, error) {
//			return TicketStatus{}, nil
//		})
//
// See [Plugin.Tool] for the shared name space and registration rules.
func (s *SubPlugin) Tool(name string) *toolBuilder {
	return registerTool(&s.scope, name)
}

// toolBuilder collects tool settings and binds its typed callback.
type toolBuilder struct {
	scope             *pluginScope
	name              string
	description       string
	effect            tool.Effect
	defaultPolicy     tool.Default
	access            tool.Access
	allowlist         []string
	permission        permission.Permission
	reentrant         bool
	visibility        pb.ToolVisibility
	visibleWhen       VisibilityCheck
	invalidVisibility bool
	handles           int
	afterHandle       bool
	prepare           func(map[string][]byte) (toolRoute, error)
}

// registerTool reserves the tool's position in the shared registration order.
func registerTool(scope *pluginScope, name string) *toolBuilder {
	scope.plugin.checkRegistration()
	b := &toolBuilder{scope: scope, name: name}
	scope.plugin.tools = append(scope.plugin.tools, toolDeclaration{Name: name, Prepare: b.collect})
	return b
}

// Description sets the text shown in the tool catalog.
//
//	p.Tool("lookup").Description("Look up a record").
//		Handle(func(c *sdk.ToolContext, query TicketQuery) (TicketStatus, error) {
//			return TicketStatus{}, nil
//		})
//
// Run rejects descriptions outside 1 to 1024 bytes. See [Plugin.Tool].
func (b *toolBuilder) Description(description string) *toolBuilder {
	b.checkChange()
	b.description = description
	return b
}

// Effect declares the possible side effects.
//
//	p.Tool("lookup").Description("Look up a record").Effect(tool.ReadOnly).
//		Handle(func(c *sdk.ToolContext, query TicketQuery) (TicketStatus, error) {
//			return TicketStatus{}, nil
//		})
//
// The default is tool.Unspecified. Run rejects unknown values. See [Plugin.Tool].
func (b *toolBuilder) Effect(effect tool.Effect) *toolBuilder {
	b.checkChange()
	b.effect = effect
	return b
}

// DefaultPolicy sets the policy Core uses when there is no override.
//
//	p.Tool("lookup").Description("Look up a record").DefaultPolicy(tool.DefaultConfirm).
//		Handle(func(c *sdk.ToolContext, query TicketQuery) (TicketStatus, error) {
//			return TicketStatus{}, nil
//		})
//
// The default is tool.DefaultAllow. See [Plugin.Tool].
func (b *toolBuilder) DefaultPolicy(policy tool.Default) *toolBuilder {
	b.checkChange()
	b.defaultPolicy = policy
	return b
}

// Access sets the tool access level and copies the allowlist.
//
//	p.Tool("lookup").Description("Look up a record").Access(tool.AccessAllowlist, "support-ui").
//		Handle(func(c *sdk.ToolContext, query TicketQuery) (TicketStatus, error) {
//			return TicketStatus{}, nil
//		})
//
// tool.AccessAllowlist requires at least one ID. Other levels must omit IDs.
// Tool registration rejects repeated IDs. RPC registration accepts them.
// See [Plugin.Tool].
func (b *toolBuilder) Access(access tool.Access, ids ...string) *toolBuilder {
	b.checkChange()
	b.access, b.allowlist = access, slices.Clone(ids)
	return b
}

// Permission requires the trusted actor to hold any of the listed permissions.
//
//	p.Tool("lookup").Description("Look up a record").Permission(permission.ChatAdmin).
//		Handle(func(c *sdk.ToolContext, query TicketQuery) (TicketStatus, error) {
//			return TicketStatus{}, nil
//		})
//
// A zero permission clears the requirement. See [Plugin.Tool].
func (b *toolBuilder) Permission(required permission.Permission) *toolBuilder {
	b.checkChange()
	b.permission = required
	return b
}

// VisibilityCheck decides whether a tool's full definition is shown to the model up front.
type VisibilityCheck func(*VisibilityContext) (bool, error)

// Visible shows the full tool definition up front, always with no argument
// or only when a read-only check returns true. Omit Visible to defer loading.
// A false result, a check error or a sleeping provider defers conditional tools.
// Administrator policy can still disable the tool. Do not call tool.List in a check.
// Run rejects multiple checks or a nil check.
// See [github.com/AlonaBot/AlonaBot/sdk/visible] for ready-made checks.
//
//	p.Tool("lookup").Description("Look up a record").
//		Visible(func(c *sdk.VisibilityContext) (bool, error) {
//			return c.AdapterID() == "telegram", nil
//		}).Handle(func(c *sdk.ToolContext, query TicketQuery) (TicketStatus, error) {
//			return TicketStatus{}, nil
//		})
//
// See [Plugin.Tool].
func (b *toolBuilder) Visible(check ...VisibilityCheck) *toolBuilder {
	b.checkChange()
	switch {
	case len(check) == 0:
		b.visibility, b.visibleWhen = pb.ToolVisibility_TOOL_VISIBILITY_ALWAYS, nil
	case len(check) == 1 && check[0] != nil:
		b.visibility, b.visibleWhen = pb.ToolVisibility_TOOL_VISIBILITY_CONDITIONAL, check[0]
	default:
		b.invalidVisibility = true
	}
	return b
}

// Reentrant permits reentry subject to Core access and depth checks.
//
//	p.Tool("lookup").Description("Look up a record").Reentrant().
//		Handle(func(c *sdk.ToolContext, query TicketQuery) (TicketStatus, error) {
//			return TicketStatus{}, nil
//		})
//
// See [Plugin.Tool].
func (b *toolBuilder) Reentrant() *toolBuilder {
	b.checkChange()
	b.reentrant = true
	return b
}

// checkChange records settings changed after Handle for startup validation.
func (b *toolBuilder) checkChange() {
	b.scope.plugin.checkRegistration()
	if b.handles != 0 {
		b.afterHandle = true
	}
}

// collect checks the callback count before resolving the tool's schemas.
func (b *toolBuilder) collect(schemas map[string][]byte) (toolRoute, error) {
	if b.handles != 1 || b.afterHandle {
		return toolRoute{}, errcode.InvalidArgument.New("tool requires exactly one Handle as the last registration step")
	}

	if b.invalidVisibility {
		return toolRoute{}, errcode.InvalidArgument.New("Visible accepts at most one non-nil check")
	}
	route, err := b.prepare(schemas)
	route.visibleWhen = b.visibleWhen
	return route, err
}

// Handle binds the tool callback and infers both JSON types from its signature.
//
//	p.Tool("lookup").Description("Look up a record").
//		Handle(func(c *sdk.ToolContext, query TicketQuery) (TicketStatus, error) {
//			return TicketStatus{}, nil
//		})
//
// The input must encode an object. Run checks the callback and schemas at startup.
// Handle must be the final step and is required; a missing or repeated
// Handle fails startup with an error that names the tool. See [Plugin.Tool].
func (b *toolBuilder) Handle[In, Out any](handler func(*ToolContext, In) (Out, error)) {
	b.scope.plugin.checkRegistration()
	b.handles++
	b.prepare = func(schemas map[string][]byte) (toolRoute, error) {
		if handler == nil {
			return toolRoute{}, errcode.InvalidArgument.New("tool handler is nil")
		}
		if b.effect < tool.Unspecified || b.effect > tool.Destructive {
			return toolRoute{}, errcode.InvalidArgument.Errorf("unknown tool effect %d", b.effect)
		}
		return prepareTool(b.scope.plugin, schemas, b.scope.subID, b.spec(), b.permission.Names(), handler)
	}
}

// spec maps SDK defaults and the validated effect to wire fields.
func (b *toolBuilder) spec() *pb.ToolSpec {
	spec := &pb.ToolSpec{
		Visibility: b.visibility,
		Name:       b.name, Description: b.description, AllowlistPluginIds: b.allowlist, Reentrant: b.reentrant, Effect: pb.ToolEffect(b.effect),
	}
	switch b.defaultPolicy {
	case tool.DefaultAllow:
		spec.DefaultPolicy = pb.ToolPolicy_TOOL_POLICY_ALLOW
	case tool.DefaultConfirm:
		spec.DefaultPolicy = pb.ToolPolicy_TOOL_POLICY_CONFIRM
	}
	switch b.access {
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
func prepareTool[In, Out any](plugin *Plugin, schemas map[string][]byte, subID string, spec *pb.ToolSpec, permissions []string, handler func(*ToolContext, In) (Out, error)) (toolRoute, error) {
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
	inputID = registry.SchemaID(schemas, plugin.binding.Entry, inputID)
	outputID = registry.SchemaID(schemas, plugin.binding.Entry, outputID)
	inputSchema, err := bindPayloadSchema[In](plugin, inputID, true)
	if err != nil {
		return toolRoute{}, err
	}
	outputSchema, err := bindPayloadSchema[Out](plugin, outputID, false)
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
			slog.Error("tool output schema validation failed", "schema_id", outputID)
			return nil, errors.Join(handlerErr, fmt.Errorf("%w: %w", errcode.Internal.New("invalid tool output"), err))
		}
		return encoded, handlerErr
	}}, nil
}
