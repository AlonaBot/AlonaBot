package sdk

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"runtime/debug"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	eventapi "github.com/AlonaBot/AlonaBot/sdk/event"
	"github.com/AlonaBot/AlonaBot/sdk/internal/convert"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
	"github.com/AlonaBot/AlonaBot/sdk/message"
	permissionapi "github.com/AlonaBot/AlonaBot/sdk/permission"
	"google.golang.org/protobuf/proto"
)

type hookRoute struct {
	scope       *pluginScope
	permission  permissionapi.Permission
	id          string
	phase       pb.HookPhase
	event       eventapi.Type
	priority    int32
	handler     any
	handles     int
	afterHandle bool
	idSet       bool
}

// addHook 在注册期追加当前作用域的 Hook，留待收集阶段校验。
func (r *pluginScope) addHook(id string, phase pb.HookPhase, event eventapi.Type) *hookRoute {
	r.plugin.checkRegistration()
	route := &hookRoute{scope: r, id: id, phase: phase, event: event}
	r.plugin.hooks = append(r.plugin.hooks, route)
	return route
}

// touch 检查钩子仍可登记，且记录 Handle 后继续设定的无效调用顺序。
func (r *hookRoute) touch() {
	r.scope.plugin.checkRegistration()
	if r.handles != 0 {
		r.afterHandle = true
	}
}

// PreEvent 开始登记一种事件的业务载荷改写 Hook。
func (p *Plugin) PreEvent(event eventapi.Type) *PreEventBuilder {
	return &PreEventBuilder{route: p.scope.addHook("", pb.HookPhase_HOOK_PHASE_PRE_EVENT, event)}
}

// PreEvent 开始登记子插件的业务载荷改写 Hook。
func (s *SubPlugin) PreEvent(event eventapi.Type) *PreEventBuilder {
	return &PreEventBuilder{route: s.scope.addHook("", pb.HookPhase_HOOK_PHASE_PRE_EVENT, event)}
}

// PreEventBuilder 构建 PreEvent Hook，Handle 的输入和输出载荷类型均须与事件一致。
type PreEventBuilder struct{ route *hookRoute }

// ID 设置 Hook 路由的稳定身份。
func (b *PreEventBuilder) ID(routeID string) *PreEventBuilder {
	b.route.touch()
	b.route.id = routeID
	b.route.idSet = true
	return b
}

// Priority 设置 Hook 优先级，数值越小越先执行。
func (b *PreEventBuilder) Priority(p int32) *PreEventBuilder {
	b.route.touch()
	b.route.priority = p
	return b
}

// Handle 设置 func(*PreEventContext, P) (P, error)，返回 nil 载荷时保留当前内容。
func (b *PreEventBuilder) Handle(h any) {
	b.route.scope.plugin.checkRegistration()
	b.route.handles++
	b.route.handler = h
}

// BeforeSend 开始注册消息链改写 Hook。
func (p *Plugin) BeforeSend() *BeforeSendBuilder {
	return &BeforeSendBuilder{route: p.scope.addHook("", pb.HookPhase_HOOK_PHASE_BEFORE_SEND, eventapi.Type{})}
}

// BeforeSend 开始登记子插件的消息链改写 Hook。
func (s *SubPlugin) BeforeSend() *BeforeSendBuilder {
	return &BeforeSendBuilder{route: s.scope.addHook("", pb.HookPhase_HOOK_PHASE_BEFORE_SEND, eventapi.Type{})}
}

// BeforeSendBuilder 构建发送前的改链或拒绝 Hook。
type BeforeSendBuilder struct{ route *hookRoute }

// ID 设置 Hook 路由的稳定身份。
func (b *BeforeSendBuilder) ID(routeID string) *BeforeSendBuilder {
	b.route.touch()
	b.route.id = routeID
	b.route.idSet = true
	return b
}

// Priority 设置 Hook 优先级，数值越小越先执行。
func (b *BeforeSendBuilder) Priority(p int32) *BeforeSendBuilder {
	b.route.touch()
	b.route.priority = p
	return b
}

// Handle 设置改链函数；返回 nil Chain 保留当前内容，返回错误拒绝本次操作。
func (b *BeforeSendBuilder) Handle(h func(c *BeforeSendContext, to string, m message.Chain) (message.Chain, error)) {
	b.route.scope.plugin.checkRegistration()
	b.route.handles++
	b.route.handler = h
}

// AfterSend 开始注册发送结果观察 Hook。
func (p *Plugin) AfterSend() *AfterSendBuilder {
	return &AfterSendBuilder{route: p.scope.addHook("", pb.HookPhase_HOOK_PHASE_AFTER_SEND, eventapi.Type{})}
}

// AfterSend 开始登记子插件的发送结果观察 Hook。
func (s *SubPlugin) AfterSend() *AfterSendBuilder {
	return &AfterSendBuilder{route: s.scope.addHook("", pb.HookPhase_HOOK_PHASE_AFTER_SEND, eventapi.Type{})}
}

// AfterSendBuilder 构建观察最终发送结果的 Hook。
type AfterSendBuilder struct{ route *hookRoute }

// ID 设置 Hook 路由的稳定身份。
func (b *AfterSendBuilder) ID(routeID string) *AfterSendBuilder {
	b.route.touch()
	b.route.id = routeID
	b.route.idSet = true
	return b
}

// Priority 设置 Hook 优先级，数值越小越先执行。
func (b *AfterSendBuilder) Priority(p int32) *AfterSendBuilder {
	b.route.touch()
	b.route.priority = p
	return b
}

// Handle 设置观察函数；其错误由 Core 记录，不改变原发送结果。
func (b *AfterSendBuilder) Handle(h func(c *AfterSendContext, to string, res *message.SendResult, sendErr error) error) {
	b.route.scope.plugin.checkRegistration()
	b.route.handles++
	b.route.handler = h
}

// collectHooks 登记有效的 Hook 及所属子插件，并汇总签名、路由 ID 与权限错误。
func collectHooks(root *Plugin, reg *registration) error {
	// 1. 预先登记已有路由的 ID，防止 Hook 与其他类型的路由冲突。
	seen := make(map[string]bool)
	for _, route := range buildRegister(reg, "{}", nil).Routes {
		seen[route.GetRouteId()] = true
	}

	// 2. 检查候选 Hook 后，将有效项及其作用域写入注册结果。
	var errs []error
	for _, pending := range root.hooks {
		route := *pending
		if !route.idSet {
			switch route.phase {
			case pb.HookPhase_HOOK_PHASE_PRE_EVENT:
				route.id = "pre_event:" + route.event.Name()
			case pb.HookPhase_HOOK_PHASE_BEFORE_SEND:
				route.id = "before_send"
			case pb.HookPhase_HOOK_PHASE_AFTER_SEND:
				route.id = "after_send"
			}
		}

		expected := "func(*sdk.BeforeSendContext, string, message.Chain) (message.Chain, error)"
		if route.phase == pb.HookPhase_HOOK_PHASE_AFTER_SEND {
			expected = "func(*sdk.AfterSendContext, string, *message.SendResult, error) error"
		} else if route.phase == pb.HookPhase_HOOK_PHASE_PRE_EVENT {
			expected = fmt.Sprintf("func(*sdk.PreEventContext, %s) (%s, error)", route.event.PayloadType(), route.event.PayloadType())
			if err := route.event.Check(); err != nil {
				errs = append(errs, fmt.Errorf("hook route %q: expected %s: %w", route.id, expected, err))
				continue
			}
		}

		t := reflect.TypeOf(route.handler)
		valid := route.handles == 1 && !route.afterHandle && t != nil && t.Kind() == reflect.Func && !reflect.ValueOf(route.handler).IsNil()
		if valid && route.phase == pb.HookPhase_HOOK_PHASE_PRE_EVENT {
			valid = !t.IsVariadic() && t.NumIn() == 2 && t.In(0) == preEventContextType && t.In(1) == route.event.PayloadType() && t.NumOut() == 2 && t.Out(0) == route.event.PayloadType() && t.Out(1) == errorType
		}
		if !valid {
			errs = append(errs, fmt.Errorf("hook route %q: expected exactly one Handle with %s; got %T (%d calls)", route.id, expected, route.handler, route.handles))
			continue
		}
		if route.id == "" || seen[route.id] {
			errs = append(errs, fmt.Errorf("hook route %q has empty or duplicate route_id; use .ID to distinguish routes", route.id))
			continue
		}
		seen[route.id] = true

		collected := route
		if inherited := route.scope.commands.permission; inherited != nil {
			collected.permission = *inherited
		}
		if err := checkPermission(collected.permission); err != nil {
			errs = append(errs, fmt.Errorf("hook route %q: %w", route.id, err))
			continue
		}
		reg.hooks = append(reg.hooks, collected)
		reg.subPlugins[route.id] = route.scope.subID
	}

	return errors.Join(errs...)
}

// appendHookRoutes 把已收集的 Hook 加入 REGISTER，只有 PreEvent 声明事件类型筛选。
func appendHookRoutes(reg *registration, registration *pb.Register) {
	for _, route := range reg.hooks {
		spec := &pb.HookSpec{Phase: route.phase}
		if route.phase == pb.HookPhase_HOOK_PHASE_PRE_EVENT {
			spec.EventTypeFilter = []string{route.event.Name()}
		}

		registration.Routes = append(registration.Routes, &pb.RouteDescriptor{RouteId: route.id, Kind: pb.RouteKind_ROUTE_KIND_HOOK, Priority: route.priority, RequiredPermissions: route.permission.Names(), Spec: &pb.RouteDescriptor_Hook{Hook: spec}})
	}
}

type editingContextKey struct{}

// Editing 返回出站 Hook 本次编辑的消息句柄；发送与其他 Handler 返回空串。
func (c *invocation) Editing() string {
	ref, _ := c.ctx.Value(editingContextKey{}).(string)
	return ref
}

// hookHandler 按冻结的路由 ID 分派钩子，未匹配时返回 false。
func hookHandler(reg *registration) func(context.Context, *wire.Inbound) (wire.Response, bool) {
	routes := make(map[string]hookRoute, len(reg.hooks))
	for _, route := range reg.hooks {
		routes[route.id] = route
	}
	return func(ctx context.Context, in *wire.Inbound) (wire.Response, bool) {
		route, ok := routes[in.Target]
		if !ok {
			return wire.Response{}, false
		}
		return invokeHook(ctx, in, route), true
	}
}

// invokeHook 执行目标阶段的 Hook，并将该阶段的结果或安全错误交回 Core。
func invokeHook(ctx context.Context, in *wire.Inbound, route hookRoute) (response wire.Response) {
	// 1. 按 route_id 对应的阶段解码，并建立本次 Hook 的有效调用上下文。
	var request proto.Message
	switch route.phase {
	case pb.HookPhase_HOOK_PHASE_PRE_EVENT:
		request = &pb.PreEventRequest{}
	case pb.HookPhase_HOOK_PHASE_BEFORE_SEND:
		request = &pb.BeforeSendRequest{}
	case pb.HookPhase_HOOK_PHASE_AFTER_SEND:
		request = &pb.AfterSendRequest{}
	}
	if err := decodeInvocation(in.Payload, request); err != nil {
		return dispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, err.Error())
	}
	if request.(interface{ GetRouteId() string }).GetRouteId() != in.Target {
		return dispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "hook route_id does not match target")
	}
	ctx, cancel := context.WithCancel(ctx)
	scope, _ := ctx.Value(pluginContextKey{}).(pluginScope)
	c := &invocation{plugin: scope.plugin, subID: scope.subID, ctx: ctx, inbound: in}
	c.freezeProfile(request.(interface{ GetContext() *pb.InvocationContext }).GetContext())
	bindServiceContext(c)
	c.active.Store(true)
	defer func() {
		c.propagationMu.Lock()
		c.active.Store(false)
		c.propagationMu.Unlock()
		cancel()
		if p := recover(); p != nil {
			c.Logger().Error("hook panic", "panic", fmt.Sprint(p), "stack", string(debug.Stack()))
			response = dispatchError(pb.ErrorCode_ERROR_CODE_INTERNAL, "hook panicked")
		}
	}()

	// 2. 插件只回传当前阶段允许改写的数据；出站上下文包含本次编辑句柄。
	var result proto.Message
	var err error
	switch request := request.(type) {
	case *pb.PreEventRequest:
		c.event = request.Event
		if request.GetEvent().GetEventType() != route.event.Name() {
			return dispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "pre-event type does not match registered filter")
		}
		out := &pb.PreEventResult{Propagation: pb.Propagation_PROPAGATION_CONTINUE}
		out.EventPayload, err = invokePreEvent(c, route)
		c.propagationMu.Lock()
		if c.stopped {
			out.Propagation = pb.Propagation_PROPAGATION_STOP
		}
		c.active.Store(false)
		c.propagationMu.Unlock()
		result = out
	case *pb.BeforeSendRequest:
		bindOutboundHook(c, request.Context, request.Operation, request.Target, request.GetEditedPlatformMessageId())
		var chain message.Chain
		chain, err = route.handler.(func(*BeforeSendContext, string, message.Chain) (message.Chain, error))(&BeforeSendContext{outboundContext{callContext{c}, sessionView{c}}}, convert.SessionFromProto(request.Target), convert.ChainFromProto(request.Chain, request.Target))
		out := &pb.BeforeSendResult{}
		if err == nil && chain != nil {
			out.Chain, err = convert.ChainToProto(chain, request.Target)
		}
		result = out
	case *pb.AfterSendRequest:
		bindOutboundHook(c, request.Context, request.Operation, request.Target, request.GetEditedPlatformMessageId())
		var sendErr error
		if request.Error != nil {
			sendErr = convert.ErrorFromProto(request.Error)
		}
		err = route.handler.(func(*AfterSendContext, string, *message.SendResult, error) error)(&AfterSendContext{outboundContext{callContext{c}, sessionView{c}}}, convert.SessionFromProto(request.Target), convert.SendResultFromProto(request.Result), sendErr)
		result = &pb.AfterSendResult{}
	}

	// 3. 将 Handler 错误转换为安全错误，成功时编码本阶段的结果。
	if err != nil {
		var public *Error
		if errors.As(err, &public) {
			return wire.Response{Err: convert.ErrorToProto(public)}
		}
		c.Logger().Error("hook returned an error", "error", err)
		return dispatchError(pb.ErrorCode_ERROR_CODE_INTERNAL, "hook returned an error")
	}
	payload, err := registry.EncodeProtoPayload(result)
	if err != nil {
		return dispatchError(pb.ErrorCode_ERROR_CODE_INTERNAL, "encode hook result: "+err.Error())
	}
	return wire.Response{Payload: payload}
}

// bindOutboundHook 写入出站钩子的 actor、defaultTarget 和 chatType；仅编辑调用另外绑定 ctx 中的原消息句柄。
func bindOutboundHook(c *invocation, invocation *pb.InvocationContext, op pb.SendOperation, target *pb.Target, edited string) {
	c.actor = invocation.GetActor()
	c.defaultTarget = invocation.GetDefaultTarget()
	c.chatType = invocation.GetChatType()
	if op == pb.SendOperation_SEND_OPERATION_EDIT {
		c.ctx = context.WithValue(c.ctx, editingContextKey{}, message.Ref(convert.SessionFromProto(target), edited, target.GetAdapterInstanceId()))
	}
}

// invokePreEvent 调用 PreEvent Handler 并编码替换载荷；nil 结果表示保留原载荷。
func invokePreEvent(c *invocation, route hookRoute) (*pb.EventPayload, error) {
	// 1. 校验标准载荷类型，或按登记的版本解码 Adapter 扩展载荷。
	var payload reflect.Value
	if route.event.IsAdapter() {
		raw, ok := c.Event().Payload.(*message.AdapterEventPayload)
		if !ok || raw.Version != route.event.Version() {
			return nil, fmt.Errorf("adapter event payload does not match registered version %d", route.event.Version())
		}
		payload = reflect.New(route.event.PayloadType().Elem())
		if err := json.Unmarshal([]byte(raw.PayloadJSON), payload.Interface()); err != nil {
			return nil, fmt.Errorf("decode adapter event payload: %w", err)
		}
	} else {
		payload = reflect.ValueOf(c.Event().Payload)
		if !payload.IsValid() || payload.Type() != route.event.PayloadType() || payload.IsNil() {
			return nil, errors.New("pre-event payload type mismatch")
		}
	}

	// 2. 执行 Handler，只在成功且返回非 nil 时生成替换载荷。
	values := reflect.ValueOf(route.handler).Call([]reflect.Value{reflect.ValueOf(&PreEventContext{c.eventView()}), payload})
	if !values[1].IsNil() {
		return nil, values[1].Interface().(error)
	}
	if values[0].IsNil() {
		return nil, nil
	}

	// 3. 按原事件类型编码替换载荷。
	var rewritten message.Payload
	if route.event.IsAdapter() {
		encoded, err := json.Marshal(values[0].Interface())
		if err != nil {
			return nil, fmt.Errorf("encode adapter event payload: %w", err)
		}
		rewritten = &message.AdapterEventPayload{Version: route.event.Version(), PayloadJSON: string(encoded)}
	} else {
		rewritten = values[0].Interface().(message.Payload)
	}

	event, err := convert.EventToProto(&message.Event{Type: route.event.Name(), Session: c.Session(), AdapterInstanceID: c.event.GetAdapterInstanceId(), Payload: rewritten})
	if err != nil {
		return nil, err
	}
	if edited := event.GetEventPayload().GetMessageEdited(); edited != nil {
		// An edited-message rewrite preserves the legacy wire field outside the SDK payload.
		edited.OldChain = c.event.GetEventPayload().GetMessageEdited().GetOldChain()
	}
	return event.EventPayload, nil
}
