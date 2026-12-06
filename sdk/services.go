package sdk

import (
	"context"
	"errors"
	"fmt"
	"runtime/debug"
	"slices"
	"strings"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
	permissionapi "github.com/AlonaBot/AlonaBot/sdk/permission"
	"google.golang.org/protobuf/proto"
)

type serviceRegistry = registry.Services[*ServiceContext, permissionapi.Permission]
type serviceRoute = registry.Service[*ServiceContext]

// collectServices 重建根插件的服务、Schema 和诊断，写入 reg.services；返回全部登记错误。
func collectServices(root *Plugin, reg *registration) error {
	r := &root.services
	r.Schemas = generatedFor(root).ServiceSchemas
	r.Services = nil
	r.Errs = nil
	seen := make(map[string]bool)
	for _, b := range r.Builders {
		component, name, ok := strings.Cut(b.Target, "/")
		_, componentError := validate.PluginID(component)
		invalidDeclaration := !ok || !validate.IsServiceName(name) || component != "@agent" && componentError != nil
		if b.Target == "" && b.Name != "" { // 本组件自有服务只声明名称，归属在注册时确定。
			invalidDeclaration = !validate.IsServiceName(b.Name)
		}
		if invalidDeclaration || b.Encoding == pb.PayloadEncoding_PAYLOAD_ENCODING_UNSPECIFIED {
			r.Errs = append(r.Errs, fmt.Errorf("service %q has an invalid declaration", b.Target))
			continue
		}
		if seen[b.Name] {
			r.Errs = append(r.Errs, fmt.Errorf("service %q registered twice", b.Name))
			continue
		}
		seen[b.Name] = true
		if b.Handles != 1 || b.AfterHandle {
			r.Errs = append(r.Errs, fmt.Errorf("service %q has invalid Handle sequence", b.Target))
			continue
		}
		route, err := b.Prepare()
		if err != nil {
			r.Errs = append(r.Errs, fmt.Errorf("service %q: %w", b.Target, err))
			continue
		}
		r.Services = append(r.Services, route)
	}
	reg.services = r.Services
	registration := &pb.Register{CandidateConfigJson: "{}"}
	appendServiceRoutes(reg, registration)
	r.Errs = append(r.Errs, validate.Register(registration))
	return errors.Join(r.Errs...)
}

// checkServiceTargets 使用启动身份检查归属；@agent 的角色解析留给 Broker。
func checkServiceTargets(root *Plugin, pluginID string) error {
	var errs []error
	for _, b := range root.services.Builders {
		if b.Target == "" && b.Name != "" {
			continue
		}
		component, _, _ := strings.Cut(b.Target, "/")
		if component != pluginID && component != "@agent" {
			errs = append(errs, fmt.Errorf("service %q does not belong to plugin %q", b.Target, pluginID))
		}
	}
	return errors.Join(errs...)
}

// appendServiceRoutes 向 registration.Routes 追加冻结的 RPC 描述副本，保留既有路由。
func appendServiceRoutes(reg *registration, registration *pb.Register) {
	for _, service := range reg.services {
		registration.Routes = append(registration.Routes, proto.Clone(service.Descriptor).(*pb.RouteDescriptor))
	}
}

type serviceContextKey struct{}

// bindServiceContext 替换 c.ctx 以暴露本次父调用，继承原上下文的值、期限与取消。
func bindServiceContext(c *invocation) { c.ctx = context.WithValue(c.ctx, serviceContextKey{}, c) }

// Caller 返回 Core 下发的直接调用方插件 ID；Core 发起 RPC 时为空。
func (c *invocation) Caller() string { return c.caller }

// Reentrant 返回本次服务或工具调用的祖先链是否已包含当前插件。
func (c *invocation) Reentrant() bool { return c.reentrant }

// Reentrant 返回本次服务调用的祖先链是否已包含当前插件。
func (c *ServiceContext) Reentrant() bool { return c.call.Reentrant() }

// serviceHandler 索引冻结的 RPC 路由，命中时解包并执行服务。
func serviceHandler(reg *registration) func(context.Context, *wire.Inbound) (wire.Response, bool) {
	routes := make(map[string]serviceRoute, len(reg.services))
	for _, service := range reg.services {
		routes[service.Descriptor.GetRouteId()] = service
	}
	return func(ctx context.Context, in *wire.Inbound) (wire.Response, bool) {
		service, ok := routes[in.Target]
		if !ok {
			return wire.Response{}, false
		}
		return invokeService(ctx, in, service), true
	}
}

// invokeService 验证声明后的 RPC 输入并执行服务；父调用随回调退出失效，载荷可与业务错误并存。
func invokeService(ctx context.Context, in *wire.Inbound, service serviceRoute) (response wire.Response) {
	// 1. 校验 Core 的调用封装和输入声明，解码成功后才进入用户函数。
	request := &pb.ServiceInvocation{}
	if err := decodeInvocation(in.Payload, request); err != nil {
		return dispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, err.Error())
	}
	descriptor := service.Descriptor
	if request.GetRouteId() != in.Target || request.GetEncoding() != descriptor.GetService().GetEncoding() || request.GetSchemaId() != descriptor.GetInputSchemaId() || request.GetSchemaVersion() != descriptor.GetInputSchemaVersion() {
		return dispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "service invocation does not match registered input")
	}

	// 2. 将父请求绑定到 Handler 有效期；恢复 panic 时记录完整堆栈。
	ctx = registry.WithStreamID(ctx, request.GetStreamId())
	ctx, cancel := context.WithCancel(ctx)
	c := &invocation{plugin: service.Plugin.(*Plugin), subID: service.SubID, ctx: ctx, inbound: in, actor: request.GetContext().GetActor(), defaultTarget: request.GetContext().GetDefaultTarget(), chatType: request.GetContext().GetChatType()}
	c.freezeProfile(request.GetContext())
	chain := request.GetContext().GetPluginChain()
	pluginID, _, _ := registry.Runtime(ctx)
	c.reentrant = slices.Contains(chain, pluginID)
	if len(chain) > 0 {
		c.caller = chain[len(chain)-1]
	}
	bindServiceContext(c)
	c.active.Store(true)
	defer func() {
		c.active.Store(false)
		cancel()
		if p := recover(); p != nil {
			c.Logger().Error("service handler panic", "panic", fmt.Sprint(p), "stack", string(debug.Stack()))
			response = dispatchError(pb.ErrorCode_ERROR_CODE_INTERNAL, "service panicked")
		}
	}()

	// 3. 输出沿用 RPC 声明的编码和 Schema，保留允许公开的业务错误。
	encoded, err := service.Invoke(&ServiceContext{c.conversation()}, request.GetPayload())
	return invocationResponse(c, descriptor, descriptor.GetService().GetEncoding(), encoded, err, "service")
}

// invocationResponse 组装工具或 RPC 回包；错误与有效结果同帧，无结果时省略载荷。
func invocationResponse(c *invocation, route *pb.RouteDescriptor, encoding pb.PayloadEncoding, encoded []byte, err error, endpoint string) wire.Response {
	response := wire.Response{Payload: wire.Payload{Encoding: encoding, SchemaID: route.GetOutputSchemaId(), SchemaVersion: route.GetOutputSchemaVersion(), Bytes: encoded}}
	if err != nil {
		message := endpoint + " returned an error"
		failure := dispatchError(pb.ErrorCode_ERROR_CODE_INTERNAL, message)
		var public *Error
		if errors.As(err, &public) {
			failure = dispatchError(pb.ErrorCode(public.Code), public.Message)
		} else {
			c.Logger().Error(message, "error", err)
		}
		response.Err = failure.Err
		if encoded == nil {
			response.Payload = wire.Payload{}
		}
	}
	return response
}

// callService 发起固定 RPC，关联有效父调用并保留错误帧中的部分结果。
func callService(ctx context.Context, session *wire.Session, target string, payload wire.Payload) (wire.Payload, error) {
	request := wire.Request{Target: target, Payload: payload}
	if c, ok := ctx.Value(serviceContextKey{}).(*invocation); ok {
		if !c.active.Load() {
			return wire.Payload{}, &Error{Code: errcode.FailedPrecondition, Message: "handler context has expired"}
		}
		request.ParentCallID = c.inbound.CallID
		request.TraceID = c.inbound.TraceID
	}
	response, err := session.Call(ctx, request)
	if err != nil {
		info := err.(*wire.CallError).ErrorInfo
		return response.Payload, &Error{Code: errcode.Code(validate.PublicCode(info.GetCode())), Message: info.GetSafeMessage()}
	}
	return response.Payload, nil
}
