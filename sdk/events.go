package sdk

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/event"
	"github.com/AlonaBot/AlonaBot/sdk/message"
	permissionapi "github.com/AlonaBot/AlonaBot/sdk/permission"
)

const commandRoutePrefix = "cmd."

// eventRoute 保存一个手动发送事件 Handler 的静态注册。
type eventRoute struct {
	RouteID                  string
	EventType                event.Type
	Handler                  any
	permission               permissionapi.Permission
	rules                    []Rule // collect 固定的调用顺序，含按钮路由。
	filter                   *event.MessageFilter
	continuation             bool
	actionID                 string
	actionVersion            uint32
	decodeButton             func(string) (any, error)
	handleButton             func(*EventContext, any) error
	handleContinuationButton func(*ContinuationContext, any) error
	subID                    string
	Priority                 int32 // 数值越小越先，缺省为 0
}

// eventRegistry 按注册顺序收集事件路由，错误由 collect 统一返回。
// 零值可用；collect 另将命令的 route_id 登记到 seen，检查跨注册器冲突。
type eventRegistry struct {
	plugin   *Plugin
	builders []*EventBuilder
	events   []eventRoute
	errs     []error
	seen     map[string]bool
}

// On 开始构建事件路由。
func (r *eventRegistry) On(routeID string, eventType event.Type) *EventBuilder {
	r.plugin.checkRegistration()
	b := &EventBuilder{plugin: r.plugin, route: eventRoute{RouteID: routeID, EventType: eventType}}
	r.builders = append(r.builders, b)
	return b
}

// EventBuilder 收集一个事件路由；Handle 结束构建。
type EventBuilder struct {
	plugin      *Plugin
	route       eventRoute
	handles     int
	afterHandle bool
	filterAgain bool // 重复声明在 collect 时报告。
	idSet       bool // 显式空 ID 在收集时拒绝。
	button      bool // 仅由类型化按钮登记开始的构建链可占用保留前缀
}

// ID 设置事件路由的稳定身份。
func (b *EventBuilder) ID(routeID string) *EventBuilder {
	b.plugin.checkRegistration()
	if b.handles != 0 {
		b.afterHandle = true
	}
	b.route.RouteID = routeID
	b.idSet = true
	return b
}

// Priority 设置路由优先级。
func (b *EventBuilder) Priority(p int32) *EventBuilder {
	b.plugin.checkRegistration()
	if b.handles != 0 {
		b.afterHandle = true
	}
	b.route.Priority = p
	return b
}

// Permission 设置事件路由权限；缺省为空集合。
func (b *EventBuilder) Permission(p permissionapi.Permission) *EventBuilder {
	b.plugin.checkRegistration()
	if b.handles != 0 {
		b.afterHandle = true
	}
	b.route.permission = p
	return b
}

// Handle 结束事件路由构建。
func (b *EventBuilder) Handle(h any) { b.plugin.checkRegistration(); b.handles++; b.route.Handler = h }

// Rule 按调用与参数顺序追加条件，全部匹配后执行 Handler。
func (b *EventBuilder) Rule(rules ...Rule) *EventBuilder {
	b.plugin.checkRegistration()
	if b.handles != 0 {
		b.afterHandle = true
	}
	b.route.rules = append(b.route.rules, rules...)
	return b
}

// Continue 让事件 Handler 在独立的延续调用中执行。
func (b *EventBuilder) Continue() *EventBuilder {
	if b.handles != 0 {
		b.afterHandle = true
	}
	b.route.continuation = true
	return b
}

// collect 重建事件路由，汇总无效的构建链、权限、Rule 与过滤条件。
func (r *eventRegistry) collect() {
	r.events = nil
	r.errs = nil

	for _, b := range r.builders {
		// 1. 确定路由 ID，检查构建链与按钮专用标识。
		route := b.route
		if route.RouteID == "" && !b.idSet {
			route.RouteID = route.EventType.Name()
		}
		if b.handles != 1 || b.afterHandle || (strings.HasPrefix(route.RouteID, buttonRoutePrefix) && !b.button) || (b.button && (route.actionID == "" || route.actionVersion == 0)) {
			r.errs = append(r.errs, fmt.Errorf("event route %q has invalid Handle sequence", route.RouteID))
			continue
		}

		// 2. 校验权限和匹配条件，再固定 Rule 顺序并登记。
		if err := checkPermission(route.permission); err != nil {
			r.errs = append(r.errs, fmt.Errorf("event route %q: %w", route.RouteID, err))
			continue
		}
		if err := checkRules(route.rules); err != nil {
			r.errs = append(r.errs, fmt.Errorf("event route %q: %w", route.RouteID, err))
			continue
		}
		if b.filterAgain {
			r.errs = append(r.errs, fmt.Errorf("event route %q declares Filter more than once", route.RouteID))
			continue
		}
		if err := checkMessageFilter(route.filter); err != nil {
			r.errs = append(r.errs, fmt.Errorf("event route %q: %w", route.RouteID, err))
			continue
		}
		route.rules = slices.Clone(route.rules)
		r.add(route)
	}
}

// add 在事件路由 ID 与 Handler 均通过校验后登记路由，失败时追加登记错误。
func (r *eventRegistry) add(route eventRoute) {
	routeID, handler := route.RouteID, route.Handler
	switch {
	case routeID == "":
		r.errs = append(r.errs, fmt.Errorf("event route is missing route_id"))
		return
	case strings.HasPrefix(routeID, commandRoutePrefix):
		r.errs = append(r.errs, fmt.Errorf("event route %q uses reserved %s prefix", routeID, commandRoutePrefix))
		return
	case r.seen[routeID]:
		r.errs = append(r.errs, fmt.Errorf("route %q registered twice; use .ID to distinguish routes", routeID))
		return
	case handler == nil:
		r.errs = append(r.errs, fmt.Errorf("handler for event route %q is nil", routeID))
		return
	}
	if err := checkEventHandler(route); err != nil {
		r.errs = append(r.errs, err)
		return
	}
	if r.seen == nil {
		r.seen = make(map[string]bool)
	}
	r.seen[routeID] = true
	r.events = append(r.events, route)
}

// commandRouteID 选取显式命令路由 ID，普通命令缺省使用点分隔的命令路径。
func commandRouteID(command command) string {
	if command.routeID != "" {
		return command.routeID
	}
	return commandRoutePrefix + strings.Join(command.Path, ".")
}

// EventType 保留事件声明的类型身份。
//
// Deprecated: 使用 event.Type。
type EventType = event.Type

var (
	// MessageCreated 绑定标准事件。
	//
	// Deprecated: 使用 event.MessageCreated。
	MessageCreated = event.MessageCreated
	// MessageEdited 绑定标准事件。
	//
	// Deprecated: 使用 event.MessageEdited。
	MessageEdited = event.MessageEdited
	// MessageDeleted 绑定标准事件。
	//
	// Deprecated: 使用 event.MessageDeleted。
	MessageDeleted = event.MessageDeleted
	// ButtonClicked 绑定标准事件。
	//
	// Deprecated: 使用 event.ButtonClicked。
	ButtonClicked = event.ButtonClicked
	// MemberJoined 绑定标准事件。
	//
	// Deprecated: 使用 event.MemberJoined。
	MemberJoined = event.MemberJoined
	// MemberLeft 绑定标准事件。
	//
	// Deprecated: 使用 event.MemberLeft。
	MemberLeft = event.MemberLeft
	// ReactionAdded 绑定标准事件。
	//
	// Deprecated: 使用 event.ReactionAdded。
	ReactionAdded = event.ReactionAdded
	// Scheduled 绑定标准事件。
	//
	// Deprecated: 使用 event.Scheduled。
	Scheduled = event.Scheduled
	// BotOnline 绑定标准事件。
	//
	// Deprecated: 使用 event.BotOnline。
	BotOnline = event.BotOnline
	// BotOffline 绑定标准事件。
	//
	// Deprecated: 使用 event.BotOffline。
	BotOffline = event.BotOffline
	// CommandInvoked 绑定标准事件。
	//
	// Deprecated: 使用 event.CommandInvoked。
	CommandInvoked = event.CommandInvoked
	// CommandMenuReady 绑定标准事件。
	//
	// Deprecated: 使用 event.CommandMenuReady。
	CommandMenuReady = event.CommandMenuReady
)

// AdapterEvent 声明 Adapter 扩展事件。
//
// Deprecated: 使用 event.AdapterEvent。
func AdapterEvent[T any](name string, version uint32) event.Type {
	return event.AdapterEvent[T](name, version)
}

// checkEventHandler 校验事件声明与 Handler 签名，区分普通调用和延续调用的 Context。
func checkEventHandler(route eventRoute) error {
	expectedContext := eventContextType
	if route.continuation {
		expectedContext = continuationContextType
	}

	event := route.EventType
	if err := event.Check(); err != nil {
		return fmt.Errorf("event route %q: %w", route.RouteID, err)
	}

	t := reflect.TypeOf(route.Handler)
	expected := fmt.Sprintf("func(%s) error or func(%s, %s) error", expectedContext, expectedContext, event.PayloadType())
	if t != nil && t.Kind() == reflect.Func && !reflect.ValueOf(route.Handler).IsNil() && !t.IsVariadic() && t.NumIn() >= 1 && t.In(0) == expectedContext && t.NumOut() == 1 && t.Out(0) == errorType && (t.NumIn() == 1 || (t.NumIn() == 2 && t.In(1) == event.PayloadType())) {
		return nil
	}
	return fmt.Errorf("event route %q: expected %s; got %T", route.RouteID, expected, route.Handler)
}

// invokeEvent 按注册声明解码事件载荷，并调用对应的 Handler；不兼容的 Adapter 扩展载荷会跳过。
func invokeEvent(c *invocation, route eventRoute) error {
	// 1. 按所声明的类型准备载荷；仅接收 Context 的 Adapter Handler 可直接执行。
	handler := reflect.ValueOf(route.Handler)
	event := route.EventType
	payload := c.Event().Payload
	var value reflect.Value
	if event.IsAdapter() {
		if handler.Type().NumIn() == 1 {
			return eventResult(handler.Call([]reflect.Value{reflect.ValueOf(c.eventHandlerView())}))
		}
		raw, ok := payload.(*message.AdapterEventPayload)
		if !ok {
			c.Logger().Error("event payload type mismatch")
			return errcode.Internal.New("event payload type mismatch")
		}
		if raw.Version != event.Version() {
			c.Logger().Warn("adapter event version mismatch", "route_id", route.RouteID, "version", raw.Version, "expected_version", event.Version())
			return nil
		}
		value = reflect.New(event.PayloadType().Elem())
		if err := json.Unmarshal([]byte(raw.PayloadJSON), value.Interface()); err != nil {
			c.Logger().Warn("decode adapter event", "route_id", route.RouteID, "event_type", event.Name(), "error_type", fmt.Sprintf("%T", err))
			return nil
		}
	} else {
		value = reflect.ValueOf(payload)
		if !value.IsValid() || value.Type() != event.PayloadType() || value.IsNil() {
			c.Logger().Error("event payload type mismatch")
			return errcode.Internal.New("event payload type mismatch")
		}
	}

	// 2. 按钮走类型化入口；普通路由按登记的签名调用。
	if route.decodeButton != nil {
		button := payload.(*message.ButtonClickedPayload)
		decoded, err := route.decodeButton(button.Value)
		if err != nil {
			c.Logger().Warn("decode button value", "route_id", route.RouteID, "error", err)
			return nil
		}
		if c.continuation {
			return route.handleContinuationButton(c.continuationView(), decoded)
		}
		return route.handleButton(&EventContext{handlerContext{c.eventView()}}, decoded)
	}
	if handler.Type().NumIn() == 1 {
		return eventResult(handler.Call([]reflect.Value{reflect.ValueOf(c.eventHandlerView())}))
	}
	return eventResult(handler.Call([]reflect.Value{reflect.ValueOf(c.eventHandlerView()), value}))
}

// eventResult 读取已校验事件 Handler 的反射返回值，保留 nil 或原始错误。
func eventResult(values []reflect.Value) error {
	if values[0].IsNil() {
		return nil
	}
	return values[0].Interface().(error)
}
