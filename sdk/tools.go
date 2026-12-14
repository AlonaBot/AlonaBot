package sdk

import (
	"context"
	"errors"
	"fmt"
	"runtime/debug"
	"slices"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
	"google.golang.org/protobuf/proto"
)

// collectTools freezes tool descriptors and their owning subplugins, returning all registration errors together.
func collectTools(root *Plugin, reg *registration) error {
	schemas := root.binding.Resources.ServiceSchemas
	seen := make(map[string]bool, len(root.tools))
	var failures []error

	// 1. Reject duplicate short names across the root plugin and subplugins.
	for _, pending := range root.tools {
		if seen[pending.Name] {
			failures = append(failures, errcode.AlreadyExists.Errorf("tool %q registered twice", pending.Name))
			continue
		}
		seen[pending.Name] = true

		tool, err := pending.Prepare(schemas)
		if err != nil {
			failures = append(failures, fmt.Errorf("prepare tool %q: %w", pending.Name, err))
			continue
		}
		reg.tools = append(reg.tools, tool)
		reg.subPlugins[tool.Descriptor.GetRouteId()] = tool.SubID
	}

	// 2. Validate the descriptors with the same REGISTER rules Core uses.
	registration := &pb.Register{CandidateConfigJson: "{}"}
	appendToolRoutes(reg, registration)
	return errors.Join(append(failures, validate.Register(registration))...)
}

// appendToolRoutes appends copies of the frozen descriptors to registration.Routes.
func appendToolRoutes(reg *registration, registration *pb.Register) {
	for _, tool := range reg.tools {
		registration.Routes = append(registration.Routes, proto.CloneOf(tool.Descriptor))
	}
}

// toolHandler indexes the tool routes and dispatches a matching request.
func toolHandler(reg *registration) func(context.Context, *wire.Inbound) (wire.Response, bool) {
	routes := make(map[string]toolRoute, len(reg.tools))
	for _, tool := range reg.tools {
		routes[tool.Descriptor.GetRouteId()] = tool
	}

	return func(ctx context.Context, in *wire.Inbound) (wire.Response, bool) {
		if in.Target == wire.ServiceToolVisibility {
			return toolVisibility(ctx, in, reg.plugin, routes), true
		}
		tool, ok := routes[in.Target]
		if !ok {
			return wire.Response{}, false
		}
		return invokeTool(ctx, in, reg.plugin, tool), true
	}
}

// invokeTool validates the input and runs the tool callback. A valid JSON result can accompany a business error.
func invokeTool(ctx context.Context, in *wire.Inbound, plugin *Plugin, tool toolRoute) (response wire.Response) {
	// 1. Match Core's request to this route and validate its input contract before calling the tool.
	request := &pb.ToolInvocation{}
	if err := decodeInvocation(in.Payload, request); err != nil {
		return dispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, err.Error())
	}
	descriptor := tool.Descriptor
	if request.GetRouteId() != in.Target || request.GetSchemaId() != descriptor.GetInputSchemaId() || request.GetSchemaVersion() != descriptor.GetInputSchemaVersion() {
		return dispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "tool invocation does not match registered input")
	}
	if _, err := validate.PluginID(request.GetCallerPluginId()); err != nil {
		return dispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "tool invocation has an invalid caller plugin ID")
	}

	// 2. Bind trusted identity and config to the callback. End the parent call when the callback exits.
	ctx, cancel := context.WithCancel(ctx)
	trusted := request.GetContext()
	pluginID, _, _, _ := registry.Runtime(ctx)
	c := &invocation{
		plugin: plugin, subID: tool.SubID, ctx: ctx, inbound: in,
		caller: request.GetCallerPluginId(), reentrant: slices.Contains(trusted.GetPluginChain(), pluginID),
		actor: trusted.GetActor(), defaultTarget: trusted.GetDefaultTarget(), chatType: trusted.GetChatType(),
	}
	c.freezeProfile(trusted)
	bindServiceContext(c)
	c.active.Store(true)
	finish := func() {
		c.active.Store(false)
		cancel()
	}
	defer func() {
		finish()
		if p := recover(); p != nil {
			c.Logger().Error("tool handler panic", "panic", fmt.Sprint(p), "stack", string(debug.Stack()))
			response = dispatchError(pb.ErrorCode_ERROR_CODE_INTERNAL, "tool panicked")
		}
	}()

	// 3. Encode the result with the declared output schema and attach any safe business error.
	encoded, err := tool.Invoke(&ToolContext{c.conversation()}, request.GetArgumentsJson(), finish)
	return invocationResponse(c, descriptor, pb.PayloadEncoding_PAYLOAD_ENCODING_JSON, encoded, err, "tool")
}
