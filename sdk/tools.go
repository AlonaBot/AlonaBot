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

// collectTools 向本次注册写入冻结工具及其子插件归属，返回全部声明错误。
func collectTools(root *Plugin, reg *registration) error {
	schemas := root.binding.Resources.ServiceSchemas
	seen := make(map[string]bool, len(root.tools))
	var failures []error

	// 1. 根插件和子插件共享稳定短名，校验前先拒绝重名。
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

	// 2. SDK 与 Core 使用同一份工具 REGISTER 校验。
	registration := &pb.Register{CandidateConfigJson: "{}"}
	appendToolRoutes(reg, registration)
	return errors.Join(append(failures, validate.Register(registration))...)
}

// appendToolRoutes 向 registration.Routes 追加冻结的工具描述副本，保留既有路由。
func appendToolRoutes(reg *registration, registration *pb.Register) {
	for _, tool := range reg.tools {
		registration.Routes = append(registration.Routes, proto.CloneOf(tool.Descriptor))
	}
}

// toolHandler 索引工具路由，命中时解包并执行工具回调。
func toolHandler(reg *registration) func(context.Context, *wire.Inbound) (wire.Response, bool) {
	routes := make(map[string]registry.Tool, len(reg.tools))
	for _, tool := range reg.tools {
		routes[tool.Descriptor.GetRouteId()] = tool
	}

	return func(ctx context.Context, in *wire.Inbound) (wire.Response, bool) {
		tool, ok := routes[in.Target]
		if !ok {
			return wire.Response{}, false
		}
		return invokeTool(ctx, in, reg.plugin, tool), true
	}
}

// invokeTool 验证独立的工具载荷，并在有效父调用内执行回调；支持有效 JSON 结果和业务错误同帧返回。
func invokeTool(ctx context.Context, in *wire.Inbound, plugin *Plugin, tool registry.Tool) (response wire.Response) {
	// 1. 只有与当前路由及其输入契约一致的 Core 请求可以进入工具。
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

	// 2. 绑定可信身份及子插件配置作用域，确保回调退出即撤销父调用。
	ctx, cancel := context.WithCancel(ctx)
	trusted := request.GetContext()
	pluginID, _, _ := registry.Runtime(ctx)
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

	// 3. 按输出 Schema 回复；工具业务失败仍可附带已校验的结果。
	encoded, err := tool.Invoke(&ToolContext{c.conversation()}, request.GetArgumentsJson(), finish)
	return invocationResponse(c, descriptor, pb.PayloadEncoding_PAYLOAD_ENCODING_JSON, encoded, err, "tool")
}
