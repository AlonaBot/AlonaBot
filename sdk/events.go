package sdk

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

const commandRoutePrefix = "cmd."

// eventRoute 保存一个手动发送事件 Handler 的静态注册。
type eventRoute struct {
	RouteID                  string
	EventType                EventType
	Handler                  any
	permission               Permission
	rules                    []Rule // collect 固定的调用顺序，含按钮路由。
	filter                   *MessageFilter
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
func (r *eventRegistry) On(routeID string, eventType EventType) *EventBuilder {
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
func (b *EventBuilder) Permission(p Permission) *EventBuilder {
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

func (r *eventRegistry) collect() {
	r.events = nil
	r.errs = nil
	for _, b := range r.builders {
		route := b.route
		if route.RouteID == "" && !b.idSet {
			route.RouteID = route.EventType.Name()
		}
		if b.handles != 1 || b.afterHandle || (strings.HasPrefix(route.RouteID, buttonRoutePrefix) && !b.button) || (b.button && (route.actionID == "" || route.actionVersion == 0)) {
			r.errs = append(r.errs, fmt.Errorf("event route %q has invalid Handle sequence", route.RouteID))
			continue
		}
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
		if err := route.filter.check(); err != nil {
			r.errs = append(r.errs, fmt.Errorf("event route %q: %w", route.RouteID, err))
			continue
		}
		route.rules = slices.Clone(route.rules)
		r.add(route)
	}
}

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

func commandRouteID(command command) string {
	if command.routeID != "" {
		return command.routeID
	}
	return commandRoutePrefix + strings.Join(command.Path, ".")
}

// EventType 绑定事件名及 Handler 的载荷类型，零值在 Run 收集注册时被拒绝。
type EventType struct {
	name    string
	payload reflect.Type
	version uint32
	adapter bool
}

// Name 返回事件的完整名称。
func (e EventType) Name() string { return e.name }

// Version 返回 Adapter 扩展事件的版本，标准事件返回 0。
func (e EventType) Version() uint32 { return e.version }

var (
	// MessageCreated 绑定新消息事件与 [message.CreatedPayload]。
	MessageCreated = EventType{name: "message.created", payload: reflect.TypeFor[*message.CreatedPayload]()}
	// MessageEdited 绑定消息编辑事件与 [message.EditedPayload]。
	MessageEdited = EventType{name: "message.edited", payload: reflect.TypeFor[*message.EditedPayload]()}
	// MessageDeleted 绑定消息删除事件与 [message.DeletedPayload]。
	MessageDeleted = EventType{name: "message.deleted", payload: reflect.TypeFor[*message.DeletedPayload]()}
	// ButtonClicked 绑定按钮点击事件与 [message.ButtonClickedPayload]。
	ButtonClicked = EventType{name: "button.clicked", payload: reflect.TypeFor[*message.ButtonClickedPayload]()}
	// MemberJoined 绑定成员加入事件与 [message.MemberPayload]。
	MemberJoined = EventType{name: "member.joined", payload: reflect.TypeFor[*message.MemberPayload]()}
	// MemberLeft 绑定成员离开事件与 [message.MemberPayload]。
	MemberLeft = EventType{name: "member.left", payload: reflect.TypeFor[*message.MemberPayload]()}
	// ReactionAdded 绑定消息回应事件与 [message.ReactionAddedPayload]。
	ReactionAdded = EventType{name: "reaction.added", payload: reflect.TypeFor[*message.ReactionAddedPayload]()}
	// Scheduled 绑定定时任务事件与 [message.ScheduledPayload]。
	Scheduled = EventType{name: "scheduled", payload: reflect.TypeFor[*message.ScheduledPayload]()}
	// BotOnline 绑定机器人上线事件与 [message.BotOnlinePayload]。
	BotOnline = EventType{name: "bot.online", payload: reflect.TypeFor[*message.BotOnlinePayload]()}
	// BotOffline 绑定机器人离线事件与 [message.BotOfflinePayload]。
	BotOffline = EventType{name: "bot.offline", payload: reflect.TypeFor[*message.BotOfflinePayload]()}
	// CommandInvoked 通过 [message.CommandInvokedPayload] 观察 Core 命令执行结果。
	CommandInvoked = EventType{name: "command.invoked", payload: reflect.TypeFor[*message.CommandInvokedPayload]()}
	// CommandMenuReady 通过 [message.CommandMenuReadyPayload] 通知手动菜单已就绪。
	CommandMenuReady = EventType{name: "bot.command_menu_ready", payload: reflect.TypeFor[*message.CommandMenuReadyPayload]()}
)

// AdapterEvent 声明 Adapter 扩展事件，T 须为结构体，Handler 接收 *T。
func AdapterEvent[T any](name string, version uint32) EventType {
	return EventType{name: name, payload: reflect.TypeFor[*T](), version: version, adapter: true}
}
func (e EventType) check() error {
	if e.payload == nil {
		return fmt.Errorf("zero EventType")
	}
	if e.adapter {
		if !validate.IsAdapterEventType(e.name) || e.version == 0 || e.payload.Elem().Kind() != reflect.Struct {
			return fmt.Errorf("invalid AdapterEvent %q: expected a valid name, nonzero version and struct payload", e.name)
		}
	} else if !validate.IsEventType(e.name) {
		return fmt.Errorf("unknown event type %q", e.name)
	}
	return nil
}
func checkEventHandler(route eventRoute) error {
	expectedContext := eventContextType
	if route.continuation {
		expectedContext = continuationContextType
	}
	event := route.EventType
	if err := event.check(); err != nil {
		return fmt.Errorf("event route %q: %w", route.RouteID, err)
	}
	t := reflect.TypeOf(route.Handler)
	expected := fmt.Sprintf("func(%s) error or func(%s, %s) error", expectedContext, expectedContext, event.payload)
	if t != nil && t.Kind() == reflect.Func && !reflect.ValueOf(route.Handler).IsNil() && !t.IsVariadic() && t.NumIn() >= 1 && t.In(0) == expectedContext && t.NumOut() == 1 && t.Out(0) == errorType && (t.NumIn() == 1 || (t.NumIn() == 2 && t.In(1) == event.payload)) {
		return nil
	}
	return fmt.Errorf("event route %q: expected %s; got %T", route.RouteID, expected, route.Handler)
}
func invokeEvent(c *invocation, route eventRoute) error {
	handler := reflect.ValueOf(route.Handler)
	event := route.EventType
	payload := c.Event().Payload
	var value reflect.Value
	if event.adapter {
		if handler.Type().NumIn() == 1 {
			return eventResult(handler.Call([]reflect.Value{reflect.ValueOf(c.eventHandlerView())}))
		}
		raw, ok := payload.(*message.AdapterEventPayload)
		if !ok {
			c.Logger().Error("event payload type mismatch")
			return errcode.Internal.New("event payload type mismatch")
		}
		if raw.Version != event.version {
			c.Logger().Warn("adapter event version mismatch", "route_id", route.RouteID, "version", raw.Version, "expected_version", event.version)
			return nil
		}
		value = reflect.New(event.payload.Elem())
		if err := json.Unmarshal([]byte(raw.PayloadJSON), value.Interface()); err != nil {
			c.Logger().Warn("decode adapter event", "route_id", route.RouteID, "event_type", event.name, "error_type", fmt.Sprintf("%T", err))
			return nil
		}
	} else {
		value = reflect.ValueOf(payload)
		if !value.IsValid() || value.Type() != event.payload || value.IsNil() {
			c.Logger().Error("event payload type mismatch")
			return errcode.Internal.New("event payload type mismatch")
		}
	}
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
func eventResult(values []reflect.Value) error {
	if values[0].IsNil() {
		return nil
	}
	return values[0].Interface().(error)
}
