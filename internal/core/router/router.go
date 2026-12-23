package router

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/AlonaBot/AlonaBot/contracts/debugapi"
	"github.com/AlonaBot/AlonaBot/contracts/i18n"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/adapter"
	"github.com/AlonaBot/AlonaBot/internal/core/host"
	"github.com/AlonaBot/AlonaBot/internal/core/metrics"
	"github.com/AlonaBot/AlonaBot/internal/core/profile"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
	"github.com/AlonaBot/AlonaBot/internal/core/tracing"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"google.golang.org/protobuf/proto"
)

const (
	traceIDBytes         = 16
	handlerSchemaVersion = 1
)

// Plugin 提供派发所需的插件身份、激活状态、静态路由、文案与 Session 调用。
type Plugin interface {
	PluginID() string
	Activated() bool
	Routes() []*pb.RouteDescriptor
	// Messages 返回当前包的只读文案目录；无资源时为 nil。
	Messages() *i18n.Catalog
	// DefaultLocale 返回当前 Session 的 Bootstrap 默认语言快照。
	DefaultLocale() string
	Call(ctx context.Context, req wire.Request) (wire.Response, error)
	// SendEvent 等待 EVENT 帧写出，不等待订阅回调。
	SendEvent(ctx context.Context, target string, ev *pb.BusEvent) error
}

type instancePlugin struct{ instance *host.Instance }

type pluginSession struct {
	plugin     Plugin
	caller     Caller // 与该 Session 的 Mux.For 绑定相同身份
	operations *operationDirectory
}

type inFlightKey struct {
	caller  Caller
	eventID string
}

// FromInstance 把真实宿主实例接入路由器，激活状态从宿主实时读取。
func FromInstance(in *host.Instance) Plugin {
	return &recordedPlugin{Plugin: &instancePlugin{instance: in}}
}

// PluginID 返回宿主实例绑定的组件 ID。
func (p *instancePlugin) PluginID() string { return p.instance.PluginID }

// Activated 在宿主已激活且 Session 尚未结束时返回 true。
func (p *instancePlugin) Activated() bool {
	if p.instance.State() != host.StateActivated {
		return false
	}
	select {
	case <-p.instance.Session.Done():
		return false
	default:
		return true
	}
}

// Routes 返回宿主实例的冻结路由描述。
func (p *instancePlugin) Routes() []*pb.RouteDescriptor { return p.instance.Routes }

// Messages 返回宿主实例的文案目录。
func (p *instancePlugin) Messages() *i18n.Catalog { return p.instance.Messages }

// DefaultLocale 返回宿主实例登记的默认语言。
func (p *instancePlugin) DefaultLocale() string { return p.instance.DefaultLocale }

// Call 将调用交给宿主实例的 Session。
func (p *instancePlugin) Call(ctx context.Context, req wire.Request) (wire.Response, error) {
	return p.instance.Session.Call(ctx, req)
}

// SendEvent 将总线事件交给宿主实例的 Session。
func (p *instancePlugin) SendEvent(ctx context.Context, target string, ev *pb.BusEvent) error {
	return p.instance.Session.SendEvent(ctx, target, ev)
}

// CommandPolicy 提供会话及命令准入与 Core 管理员身份判定。
type CommandPolicy interface {
	CheckSessionAccess(ctx context.Context, target *pb.Target) *pb.ErrorInfo
	CheckCommand(ctx context.Context, pluginID string, route *pb.RouteDescriptor, actor *pb.Actor, target *pb.Target) *pb.ErrorInfo
	IsAdmin(ctx context.Context, adapterID string, actor *pb.Actor) (bool, error)
}

// Router 并发执行有界的事件链；每条链内按稳定次序调用候选。
// mu 串行化接纳、出队和注册；链调用插件期间不持锁。
type Router struct {
	messageContent func() bool
	trace          tracing.Recorder
	agent          func(context.Context) (string, error)
	debugEvents    map[string]*debugObservation
	dispatched     func(Dispatch)
	dispatches     map[string]*dispatchState // 只在启用回调时分配，由 mu 保护。
	preEvent       func(context.Context, *pb.Event) (*pb.EventPayload, bool, error)
	profiles       profile.Reader
	ensureActive   func(context.Context, string, int64) (func(), error)
	requestTimeout time.Duration
	adapters       *adapter.Registry
	send           ServiceFunc
	prepare        func(*pb.Event, Caller, *adapter.Definitions) (*pb.Event, error)
	buttons        func(context.Context, *pb.Event) (string, string, error)
	intercept      func(context.Context, *pb.Event) bool
	policy         CommandPolicy
	commandState   func(context.Context, string, *pb.RouteDescriptor) (bool, []string, error)
	commandNames   func(string) map[string][][]string
	pluginMetadata func(context.Context, string) (string, string, error)
	commandSyncs   map[string]*commandSync // 当前运行实例身份与任务，由 mu 保护。
	menuStore      *state.Store
	matches        map[string][]commandRoute // 在 mu 下替换，路由快照发布后只读
	queue          []queuedEvent
	runningKeys    map[dispatchKey]bool // 由 mu 保护，只保留正在分发的键。
	concurrency    int
	queueEvents    int
	queueBytes     int64 // 等待队列上限，单位为编码后的字节数
	global         *wire.Budget
	queuedBytes    int64         // 等待中的事件占用，由 mu 保护
	stats          Stats         // 计数及运行状态，由 mu 保护
	drained        chan struct{} // 关闭接纳且全部运行链退出时关闭
	ctx            context.Context
	cancel         context.CancelFunc
	mu             sync.Mutex // 保护注册、在途调用、命令索引与分发状态
	plugins        map[string]*pluginSession
	restarting     map[string]routeSnapshot // 开发组件重启期间只保留事件与命令匹配数据。
	snapshots      map[string]routeSnapshot // 已提交的定位数据独立于活 Session。
	inFlight       map[inFlightKey]int      // 同事件原调用与延续可短暂重叠；仅覆盖 Plugin.Call，排队与 prepare 期间不登记
	commands       *CommandIndex            // 在 mu 下发布；已发布快照只读
	started        bool
	closed         bool
	continuations  Continuations
	metrics        *metrics.Counters
}

// New 按显式的并发和队列限额创建路由器；限额由装配处从 tune.Values 传入。
func New(opt Options) *Router {
	ctx, cancel := context.WithCancel(context.Background())

	return &Router{messageContent: opt.MessageContent, trace: opt.Trace,
		agent:    opt.Agent,
		adapters: opt.Adapters, send: opt.Send, prepare: opt.Prepare, policy: opt.Policy, buttons: opt.Buttons, intercept: opt.Intercept, preEvent: opt.PreEvent,
		profiles: opt.Profiles, ensureActive: opt.EnsureActive, requestTimeout: opt.RequestTimeout,
		concurrency: opt.Concurrency, queueEvents: opt.QueueEvents, queueBytes: opt.QueueBytes, global: opt.Global,
		ctx: ctx, cancel: cancel, drained: make(chan struct{}),
		runningKeys:   make(map[dispatchKey]bool),
		continuations: opt.Continuations, dispatched: opt.Dispatched, metrics: opt.Metrics,
		matches: make(map[string][]commandRoute), plugins: make(map[string]*pluginSession),
		restarting: make(map[string]routeSnapshot), snapshots: make(map[string]routeSnapshot),
		inFlight: make(map[inFlightKey]int), commands: &CommandIndex{},
		commandState: opt.CommandState, commandNames: opt.CommandNames, commandSyncs: make(map[string]*commandSync), menuStore: opt.MenuStore,
		pluginMetadata: opt.PluginMetadata,
	}
}

// Attach 注册一个接收派发的插件并重建命令索引；相同插件 ID 替换为新实例。
// c 必须与该 Session 的 Mux.For 使用同一个 Caller。
func (r *Router) Attach(p Plugin, c Caller) {
	defer r.scheduleCommandSync()
	id := p.PluginID()
	r.mu.Lock()
	previous := r.plugins[id]
	session := &pluginSession{plugin: p, caller: c, operations: &operationDirectory{}}
	r.plugins[id] = session
	if snapshot, ok := r.snapshots[id]; ok && snapshot.generationID == c.GenerationID {
		if snapshot.operations != nil {
			session.operations = snapshot.operations
		}

		snapshot.session = session
		snapshot.operations = session.operations
		snapshot.messages, snapshot.defaultLocale = p.Messages(), p.DefaultLocale()
		r.snapshots[id] = snapshot
	}
	r.rebuildCommands()
	r.mu.Unlock()
	// 先发布新绑定，再在锁外释放旧 Session，供等待匹配复核当前 Caller。
	if previous != nil && previous.caller != c && r.continuations != nil {
		r.continuations.Release(previous.caller)
	}
}

// Plugin 返回最近一次 Attach 的插件实例及查找结果；激活状态由调用方即时检查。
func (r *Router) Plugin(pluginID string) (Plugin, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	session, ok := r.plugins[pluginID]
	if !ok {
		return nil, false
	}
	return session.plugin, true
}

// PluginSession 返回同一次 Attach 的插件和完整调用身份；未绑定时返回 nil、零值和 false。
// 调用方可保留身份与该插件的冻结路由，并用 PluginFor 复核同代次重连后的绑定。
func (r *Router) PluginSession(pluginID string) (Plugin, Caller, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	session, ok := r.plugins[pluginID]
	if !ok {
		return nil, Caller{}, false
	}
	return session.plugin, session.caller, true
}

// PluginFor 原子核对 Caller 并返回该 Session 的插件；替换后的绑定查找失败。
func (r *Router) PluginFor(c Caller) (Plugin, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	session, ok := r.plugins[c.PluginID]
	if !ok || session.caller != c {
		return nil, false
	}
	return session.plugin, true
}

// SupportsCapability 核对当前认证 Session 的协议能力交集；旧 Session 的身份失效。
func (r *Router) SupportsCapability(c Caller, name string, version uint32) bool {
	p, ok := r.PluginFor(c)
	if !ok || !p.Activated() {
		return false
	}
	// activityPlugin 包装 instancePlugin，能力只记录在实例上。
	for {
		switch current := p.(type) {
		case *recordedPlugin:
			p = current.Plugin
		case *activityPlugin:
			p = current.Plugin
		case *instancePlugin:
			return slices.ContainsFunc(current.instance.Capabilities, func(capability *pb.ProtocolCapability) bool {
				return capability.GetName() == name && capability.GetVersion() == version
			})
		default:
			return false
		}
	}
}

// Plugins 返回当前已 Attach 的插件快照；激活状态由调用方即时检查。
func (r *Router) Plugins() []Plugin {
	r.mu.Lock()
	defer r.mu.Unlock()
	plugins := make([]Plugin, 0, len(r.plugins))
	for _, session := range r.plugins {
		plugins = append(plugins, session.plugin)
	}
	return plugins
}

// CallableRoutes 返回活跃插件和可唤醒快照中指定类别的路由副本，不触发唤醒。
func (r *Router) CallableRoutes(kind pb.RouteKind) map[string][]*pb.RouteDescriptor {
	r.mu.Lock()
	defer r.mu.Unlock()
	result := make(map[string][]*pb.RouteDescriptor)
	for id, source := range r.routeSourcesLocked() {
		for _, route := range source.routes {
			if route.GetKind() == kind {
				result[id] = append(result[id], proto.CloneOf(route))
			}
		}
	}
	return result
}

// AgentAlias 在服务目标与 allowlist 中代表当前安装的 Agent 组件。
const AgentAlias = "@agent"

// AgentID 按服务别名的解析规则返回当前 Agent，未安装时返回不可用错误。
func (r *Router) AgentID(ctx context.Context) (string, *pb.ErrorInfo) {
	return ResolveAgent(ctx, r.agent)
}

// ResolveAgent 将组件查询结果转换为服务调用与媒体授权共用的协议错误。
func ResolveAgent(ctx context.Context, agent func(context.Context) (string, error)) (string, *pb.ErrorInfo) {
	if agent != nil {
		id, err := agent(ctx)
		if err != nil {
			slog.Error("failed to resolve the current agent", "error", err)
			return "", &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_INTERNAL, SafeMessage: "resolve agent failed"}
		}
		if id != "" {
			return id, nil
		}
	}
	return "", &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_UNAVAILABLE, SafeMessage: "agent is not available"}
}

// ServiceCallable 按直接调用插件身份判断服务访问；Core 与目标自身始终允许。
// agentPluginID 非空时，allowlist 中的 [AgentAlias] 授权该插件；空值表示不解析别名。
func ServiceCallable(spec *pb.ServiceSpec, callerPluginID, targetPluginID, agentPluginID string) bool {
	return callerPluginID == "" || callerPluginID == targetPluginID ||
		spec.GetAccess() == pb.ServiceAccess_SERVICE_ACCESS_PUBLIC ||
		spec.GetAccess() == pb.ServiceAccess_SERVICE_ACCESS_ALLOWLIST &&
			(slices.Contains(spec.GetAllowlistPluginIds(), callerPluginID) ||
				agentPluginID != "" && callerPluginID == agentPluginID && slices.Contains(spec.GetAllowlistPluginIds(), AgentAlias))
}

// ServiceAccessible 与 [ServiceCallable] 判断相同，只在 allowlist 含 [AgentAlias] 且其他规则不允许时调用 agent 解析别名。
// agent 返回空 ID 表示未安装 Agent，此时别名不授权任何插件；agent 的错误原样返回。
func ServiceAccessible(ctx context.Context, spec *pb.ServiceSpec, callerPluginID, targetPluginID string, agent func(context.Context) (string, error)) (bool, error) {
	if ServiceCallable(spec, callerPluginID, targetPluginID, "") {
		return true, nil
	}
	if spec.GetAccess() != pb.ServiceAccess_SERVICE_ACCESS_ALLOWLIST || !slices.Contains(spec.GetAllowlistPluginIds(), AgentAlias) {
		return false, nil
	}
	agentPluginID, err := agent(ctx)
	if err != nil {
		return false, err
	}
	return ServiceCallable(spec, callerPluginID, targetPluginID, agentPluginID), nil
}

// Caller 返回当前已激活绑定的可信身份；替换、移除或退出后的身份不再返回。
func (r *Router) Caller(pluginID string) (Caller, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	session, ok := r.plugins[pluginID]
	if !ok || !session.plugin.Activated() {
		return Caller{}, false
	}
	return session.caller, true
}

// HasInFlight 按 event_id 检查当前 Session 是否正在调用该事件的 Handler。
// 调用返回、Router 取消或插件绑定失效后，关联立即失效。
func (r *Router) HasInFlight(c Caller, ev *pb.Event) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	session, ok := r.plugins[c.PluginID]
	if !ok || session.caller != c || !session.plugin.Activated() || r.ctx.Err() != nil {
		return false
	}
	_, ok = r.inFlight[inFlightKey{caller: c, eventID: ev.GetEventId()}]
	return ok
}

// Detach 移除插件并重建命令索引，使其退出后续事件的候选集。
func (r *Router) Detach(pluginID string) {
	defer r.scheduleCommandSync()
	r.mu.Lock()
	previous := r.plugins[pluginID]
	delete(r.plugins, pluginID)
	delete(r.matches, pluginID)
	r.rebuildCommands()
	r.mu.Unlock()

	if previous != nil && r.continuations != nil {
		r.continuations.Release(previous.caller)
	}
}

type candidate struct {
	*pluginSession
	profileID    string // 本候选准入时选定，Handler 与自动回复沿用。
	pluginID     string
	generationID string // 匹配时记录，重新核对路由后更新为当前代次。
	committed    bool   // 来自已提交快照。唤醒后的快照缺失时拒绝调用。
	route        *pb.RouteDescriptor
	names        [][]string // 路径命令匹配时从同一索引快照取得的生效命令名
	catalog      *i18n.Catalog
	locale       string
}

// messages 返回候选快照的文案目录，在线绑定沿用 Session 文案。
func (c candidate) messages() *i18n.Catalog {
	if c.pluginSession == nil {
		return c.catalog
	}
	return c.plugin.Messages()
}

// defaultLocale 返回候选快照的默认语言，在线绑定沿用 Session 语言。
func (c candidate) defaultLocale() string {
	if c.pluginSession == nil {
		return c.locale
	}
	return c.plugin.DefaultLocale()
}

// candidates 根据事件类型从可用路由来源选出候选 Handler。
func (r *Router) candidates(ev *pb.Event) []candidate {
	r.mu.Lock()
	sources := r.routeSourcesLocked()
	r.mu.Unlock()

	var candidates []candidate
	for id, source := range sources {
		for _, route := range source.routes {
			if route.GetKind() == pb.RouteKind_ROUTE_KIND_EVENT && slices.Contains(route.GetEvent().GetEventTypeFilter(), ev.GetEventType()) {
				candidates = append(candidates, candidate{pluginSession: source.session, pluginID: id, generationID: source.generationID, committed: source.committed, route: route, catalog: source.messages, locale: source.defaultLocale})
			}
		}
	}
	slices.SortFunc(candidates, func(a, b candidate) int {
		if order := cmp.Compare(a.route.GetPriority(), b.route.GetPriority()); order != 0 {
			return order
		}
		if order := cmp.Compare(a.pluginID, b.pluginID); order != 0 {
			return order
		}
		return cmp.Compare(a.route.GetRouteId(), b.route.GetRouteId())
	})
	return candidates
}

// dispatch 把一个可信事件分发给插件：依次经过会话准入、预处理、多轮等待、命令、Agent、Raw 和其余事件路由，
// 任一阶段返回 STOP 或 ctx 结束时停止。
func (r *Router) dispatch(ctx context.Context, event *trustedEvent) {
	ctx = adapter.WithDefinitions(ctx, event.definitions)
	ev := event.retained
	if r.policy != nil {
		if failure := r.policy.CheckSessionAccess(ctx, ev.GetTarget()); failure != nil {
			if failure.GetCode() == pb.ErrorCode_ERROR_CODE_PERMISSION_DENIED {
				r.metrics.Add("", "event", "denied")
			} else {
				slog.Warn(fmt.Sprintf("Failed to admit event %s to its Session: %s", ev.GetEventId(), failure.GetSafeMessage()), "event_id", ev.GetEventId(), "error", failure.GetSafeMessage())
			}
			return
		}
	}

	if event.recipient != "" {
		candidates := r.candidates(ev)
		candidates = slices.DeleteFunc(candidates, func(c candidate) bool { return c.pluginID != event.recipient })
		r.dispatchEvents(ctx, event, event.rebuild(), candidates, false, false)
		return
	}
	if ev.GetEventType() == commandInvokedEvent {
		// 命令通知保留原消息的 Actor，直接交给订阅的事件路由。
		r.dispatchEvents(ctx, event, event.rebuild(), r.candidates(ev), false, false)
		return
	}
	var candidates []candidate
	buttonClick := ev.GetEventType() == "button.clicked"
	if buttonClick {
		if r.buttons == nil {
			slog.Info("Discarded a button click because no button resolver is registered")
			return
		}

		// 先取路由快照再解析，交付前由 call 复核当前 Session 的声明。
		snapshot := r.candidates(ev)
		pluginID, routeID, err := r.buttons(ctx, ev)
		if err != nil {
			slog.Info(fmt.Sprintf("Discarded an invalid button click: %v", err), "error", err)
			return
		}
		if pluginID == "" {
			return
		}

		for _, c := range snapshot {
			if c.pluginID == pluginID && c.route.GetRouteId() == routeID {
				candidates = append(candidates, c)
			}
		}
	}

	// 1. Core 权限在进入任一路由前统一计算，来源只提供平台权限及其展开结果。
	if actor := ev.GetActor(); actor != nil {
		permissions := []string{"user"}
		for _, permission := range actor.GetPermissions() {
			if permission != "user" && permission != "admin" {
				permissions = append(permissions, permission)
			}
		}
		if r.policy != nil {
			admin, err := r.policy.IsAdmin(ctx, ev.GetAdapterId(), actor)
			if err != nil {
				slog.Warn(fmt.Sprintf("Failed to read Core Admin status for instance %s: %v", actor.GetAdapterInstanceId(), err), "adapter_instance_id", actor.GetAdapterInstanceId(), "error", err)
			} else if admin {
				permissions = append(permissions, "admin")
			}
		}
		slices.Sort(permissions)
		actor.Permissions = slices.Compact(permissions)
	}

	ev = event.rebuild()
	toMe := ev.GetEventPayload().GetMessageCreated().GetToMe()

	// 2. 预处理只回写业务载荷；后继路由从原绑定重建可信字段。
	if ctx.Err() != nil {
		return
	}
	if r.preEvent != nil {
		payload, stop, err := r.preEvent(ctx, ev)
		if err != nil {
			slog.Warn(fmt.Sprintf("Pre-event processing failed for event %s: %v", event.retained.GetEventId(), err), "event_id", event.retained.GetEventId(), "error", err)
			return
		}
		event.payload = payload
		if stop {
			return
		}
		ev = event.rebuild()
	}
	if ctx.Err() != nil {
		return
	}

	// 3. 多轮等待先于命令匹配取走匹配的消息。
	if ev.GetEventType() == "message.created" && r.continuations != nil && r.continuations.Match(ev, event.definitions) {
		return
	}

	// 4. 路径和文本命令优先；已识别路径继续保留对 Raw 的屏蔽。
	var raw []commandRoute
	if ev.GetEventType() == "message.created" {
		var stopped bool
		raw, stopped = r.dispatchCommands(ctx, ev, event)
		if stopped {
			return
		}
	}

	// 5. Agent 先于 Raw 接纳对话，其 STOP 结束整条原消息分发链；
	// 读取 Agent 身份失败时 agentID 为空，Agent 留在步骤 6 的普通事件顺序中，消息不丢失。
	var agentID string
	if ev.GetEventType() == "message.created" && r.agent != nil {
		var err error
		if agentID, err = r.agent(ctx); err != nil {
			slog.Error(fmt.Sprintf("Failed to resolve the Agent for message event %s, so it is dispatched in regular event order: %v", ev.GetEventId(), err), "event_id", ev.GetEventId(), "error", err)
		}
	}

	if agentID != "" {
		var agentRoutes []candidate
		for _, candidate := range r.candidates(ev) {
			if candidate.pluginID == agentID {
				agentRoutes = append(agentRoutes, candidate)
			}
		}
		if r.dispatchEvents(ctx, event, ev, agentRoutes, false, toMe) {
			return
		}
	}

	// 6. Raw 与其余消息事件继续沿用各自的权限、Rule 和传播控制。
	if r.dispatchRaw(ctx, ev, event, raw) {
		return
	}

	if !buttonClick {
		candidates = r.candidates(ev)
		candidates = slices.DeleteFunc(candidates, func(c candidate) bool { return c.pluginID == agentID })
	}
	r.dispatchEvents(ctx, event, ev, candidates, buttonClick, toMe)
}

// dispatchEvents 按顺序调用 candidates 的事件处理器；ctx 结束或任一候选返回 STOP 时返回 true，否则返回 false。
// toMe 取预处理前可信的 message.created 标记，供消息过滤判断。
func (r *Router) dispatchEvents(ctx context.Context, event *trustedEvent, ev *pb.Event, candidates []candidate, buttonClick, toMe bool) bool {
	for _, candidate := range candidates {
		if ctx.Err() != nil {
			return true
		}
		if !r.available(candidate) {
			continue
		}
		ctx := profile.WithView(ctx)
		if failure := r.commandPolicyFailure(ctx, &candidate, ev); failure != nil {
			r.recordRouteRejection(ctx, event.dispatch, candidate, ev, tracing.Event, failure)
			if failure.GetCode() == pb.ErrorCode_ERROR_CODE_INTERNAL {
				slog.Warn(fmt.Sprintf("Failed to admit event to route %s of component %s: %s", candidate.route.GetRouteId(), candidate.pluginID, failure.GetSafeMessage()), "plugin_id", candidate.pluginID, "route_id", candidate.route.GetRouteId(), "error", failure.GetSafeMessage())
			}
			continue
		}

		matched, err := r.matchMessageFilter(ctx, candidate.pluginID, candidate.route.GetEvent().GetMessageFilter(), ev, toMe)
		if err != nil {
			recordFilterFailure(ctx, candidate, ev, err)
		}
		if !matched {
			continue
		}

		step := routeStep(tracing.Event, "event.dispatch", candidate, ev)
		result := tracing.Record(tracing.RootContext(ctx), step, func(ctx context.Context) dispatchResult {
			return r.runEvent(ctx, event, ev, candidate)
		}, dispatchResult.eventOutcome)
		if result.stopped() {
			return true
		}
	}
	return false
}

// runEvent 执行事件处理器并按传播与自动回复策略处理已解码的结果。
func (r *Router) runEvent(ctx context.Context, event *trustedEvent, ev *pb.Event, candidate candidate) dispatchResult {
	routeID := candidate.route.GetRouteId()
	started := time.Now()

	response, callError := r.call(ctx, &candidate, event, nil)
	result := dispatchResult{handlerCallResult: handlerCallResult{response: response, err: callError}}
	if callError != nil {
		slog.With("plugin_id", candidate.pluginID, "route_id", routeID).Warn(fmt.Sprintf("Failed to call event handler %s of component %s: %v", routeID, candidate.pluginID, callError), "error", callError)
	}

	if response.Err != nil && callError == nil {
		slog.With("plugin_id", candidate.pluginID, "route_id", routeID).Warn(fmt.Sprintf("Event handler %s of component %s returned an error: %s", routeID, candidate.pluginID, response.Err.GetSafeMessage()), "code", response.Err.GetCode(), "error", response.Err.GetSafeMessage())
	}

	// 业务错误仍可能携带有效 STOP；先读取传播结果，再决定是否继续。
	if (callError != nil || response.Err != nil) && emptyOutcome(response.Payload) {
		return result
	}

	outcome, err := decodeOutcome(response.Payload)
	result.decoded, result.decodeError = outcome, err
	if err != nil {
		slog.With("plugin_id", candidate.pluginID, "route_id", routeID).Warn(fmt.Sprintf("Failed to decode the outcome from event handler %s of component %s: %v", routeID, candidate.pluginID, err), "error", err)
		return result
	}

	if outcome.GetMatched() {
		slog.Debug(fmt.Sprintf("Component %s handled %s via %s", candidate.pluginID, ev.GetEventType(), routeID), "plugin_id", candidate.pluginID, "route_id", routeID, "event_id", ev.GetEventId(), "duration_ms", time.Since(started).Milliseconds(), "propagation", outcome.GetPropagation())
	}
	if callError == nil && response.Err == nil && outcome.GetMatched() && candidate.route.GetEvent().GetHandlerMode() == pb.HandlerMode_HANDLER_MODE_AUTO_REPLY && len(outcome.GetChain().GetSegments()) != 0 {
		r.sendReply(ctx, candidate, ev, outcome.Chain, event.invocation)
	}

	return result
}

// HasRequiredPermission 在没有权限要求或 Actor 持有任意一项所需权限时放行。
func HasRequiredPermission(required, granted []string) bool {
	if len(required) == 0 {
		return true
	}
	for _, name := range required {
		if slices.Contains(granted, name) {
			return true
		}
	}
	return false
}

// permitted 判断 Actor 是否满足路由权限声明，拒绝时记录日志并计数。
func (r *Router) permitted(c candidate, ev *pb.Event) bool {
	if HasRequiredPermission(c.route.GetRequiredPermissions(), ev.GetActor().GetPermissions()) {
		return true
	}
	slog.Debug(fmt.Sprintf("Skipped route %s of component %s because the actor lacks a required permission", c.route.GetRouteId(), c.pluginID), "plugin_id", c.pluginID, "route_id", c.route.GetRouteId())
	r.metrics.Add(c.pluginID, "event", "denied")

	return false
}

// current 在持有 mu 时检查候选仍属于当前的激活绑定，隔离旧候选快照。
func (r *Router) current(c candidate) bool {
	return c.pluginSession != nil && r.ctx.Err() == nil && r.plugins[c.pluginID] == c.pluginSession && c.plugin.Activated()
}

// call 在可信事件上下文中调用候选 Handler，并记录调用前拒绝和实际调用结果。
func (r *Router) call(ctx context.Context, c *candidate, event *trustedEvent, bind func(*pb.Event) (*pb.CommandInvocation, error)) (response wire.Response, callErr error) {
	phase := debugapi.PhaseAdmission
	called := false
	// 调用前失败保留独立诊断；实际 Call 的业务错误继续由 recordOutcome 记录。
	defer func() {
		if !called && callErr != nil {
			failure := invocationError(callErr)
			if phase == debugapi.PhaseArguments {
				failure = &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, SafeMessage: callErr.Error()}
			}
			r.recordDiagnostic(ctx, event.dispatch, *c, phase, failure)
		}
	}()

	// 1. 重建可信事件；需要唤醒时重新核对会话、命令策略和配置文件。
	event.invocation = nil
	ev := event.rebuild()
	profileID := c.profileID
	if !event.deadline.IsZero() {
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, event.deadline)
		defer cancel()
	}
	if r.ensureActive != nil {
		release, err := r.ensureActive(context.WithValue(ctx, handlerAdmission{}, true), c.pluginID, int64(proto.Size(ev)))
		if err != nil {
			return wire.Response{}, err
		}
		defer release()
		if err := r.refreshWokenCandidate(c); err != nil {
			return wire.Response{}, err
		}
		if failure := r.commandPolicyFailure(profile.WithView(ctx), c, ev); failure != nil {
			return wire.Response{}, &wire.CallError{ErrorInfo: failure}
		}
		if c.profileID != profileID {
			return wire.Response{}, errors.New("handler profile changed during wake")
		}
	}
	if err := ctx.Err(); err != nil {
		return wire.Response{}, err
	}

	r.mu.Lock()
	current := r.current(*c)
	r.mu.Unlock()
	if !current {
		r.metrics.Add(c.pluginID, "event", "offline")
		return wire.Response{}, errors.New("plugin Session is no longer active")
	}

	// 2. 在静态准入和唤醒完成后复查动态可用性，拒绝时不交付媒体或参数提示。
	if c.route.GetCommand().GetDynamicAvailability() {
		available, err := queryAvailability(ctx, &Invocation{Event: ev, DefaultTarget: ev.GetTarget(), Definitions: event.definitions}, []candidate{*c})
		if err != nil {
			return wire.Response{}, err
		}
		if !available[0] {
			return wire.Response{}, &wire.CallError{ErrorInfo: &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_PERMISSION_DENIED, SafeMessage: "command is unavailable"}}
		}
	}

	// 3. 为接收 Session 准备媒体并绑定命令参数。
	prepared := ev
	if r.prepare != nil {
		var err error
		prepared, err = r.prepare(ev, c.caller, event.definitions)
		if err != nil {
			return wire.Response{}, fmt.Errorf("prepare handler event: %w", err)
		}
	}

	// 参数从接收方事件绑定，使媒体令牌与该 Session 的事件授权一致。
	var command *pb.CommandInvocation
	if bind != nil {
		var err error
		command, err = bind(prepared)
		if err != nil {
			// 参数错误的 usage 同样回复可信原消息，并保留到本条分发结束。
			event.invocation = &Invocation{Definitions: event.definitions, ProfileID: profileID, Depth: 1, PluginID: c.pluginID, RouteID: c.route.GetRouteId(), Event: proto.CloneOf(event.retained), DefaultTarget: proto.CloneOf(event.retained.GetTarget())}
			event.finished = append(event.finished, event.invocation.Begin())
			phase = debugapi.PhaseArguments
			return wire.Response{}, fmt.Errorf("%w: %w", errCommandArguments, err)
		}
	}
	request := &pb.HandlerRequest{RouteId: c.route.GetRouteId(), Event: prepared, Command: command, Context: &pb.InvocationContext{
		Actor: proto.CloneOf(event.retained.GetActor()), DefaultTarget: proto.CloneOf(event.retained.GetTarget()),
		ChatType:        event.retained.GetChatType(),
		ProfileId:       encodedProfile(profileID),
		CommandConsumed: c.route.GetKind() == pb.RouteKind_ROUTE_KIND_EVENT && event.commandConsumed,
	}}

	encoded, err := proto.Marshal(request)
	if err != nil {
		return wire.Response{}, fmt.Errorf("encode handler request: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return wire.Response{}, err
	}

	// 4. 再核对 Session，防止准备媒体期间已被替换或移除，再登记本次在途调用。
	key := inFlightKey{caller: c.caller, eventID: event.retained.GetEventId()}
	r.mu.Lock()
	if !r.current(*c) {
		r.mu.Unlock()
		r.metrics.Add(c.pluginID, "event", "offline")
		return wire.Response{}, errors.New("plugin Session is no longer active")
	}
	r.inFlight[key]++
	r.mu.Unlock()
	defer r.finishCall(key)

	inv := &Invocation{Definitions: event.definitions, ProfileID: profileID, Depth: 1, PluginID: c.pluginID, Event: prepared, DefaultTarget: proto.CloneOf(event.retained.GetTarget()), Chain: slices.Clone(request.Context.PluginChain), Scopes: slices.Clone(request.Context.Scopes), RouteID: request.RouteId, candidate: *c, request: request}
	// 根只保存入站绑定；媒体准备与插件可见载荷均不能替换回复来源。
	inv.Root = &Invocation{Definitions: event.definitions, ProfileID: profileID, PluginID: c.pluginID, RouteID: request.RouteId, Event: proto.CloneOf(event.retained), DefaultTarget: proto.CloneOf(event.retained.GetTarget())}
	inv.Root.Root = inv.Root
	event.invocation = inv
	event.finished = append(event.finished, inv.Begin())
	r.observeInvocation(ctx, inv, event.dispatch)
	observeContinuation := inv.OnContinuation
	inv.OnContinuation = func() func() {
		finish := inv.Begin()
		var observed func()
		if observeContinuation != nil {
			observed = observeContinuation()
		}
		return func() {
			if observed != nil {
				observed()
			}
			finish()
		}
	}
	called = true

	// 5. 调用 Handler，发布分发结果，并按父调用成败启动或取消已登记的续跑。
	response, err = c.plugin.Call(ctx, wire.Request{
		Target: request.RouteId, Deadline: event.deadline,
		Attach:  inv,
		Payload: wire.Payload{Encoding: pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF, SchemaID: validate.SchemaID(request), SchemaVersion: handlerSchemaVersion, Bytes: encoded},
	})
	r.countCall(c.pluginID, response, err)
	r.recordOutcome(ctx, inv, response, err)

	if r.continuations != nil {
		r.continuations.Finished(inv, err == nil && response.Err == nil)
	}
	return response, err
}

type handlerAdmission struct{}

// IsHandlerAdmission 标识尚未交付的根事件，子调用不得等待正在排空自身的重载。
func IsHandlerAdmission(ctx context.Context) bool { return ctx.Value(handlerAdmission{}) == true }

// refreshWokenCandidate 仅在当前 Session、已提交快照与生效命令名都认可原路由时更新候选。
func (r *Router) refreshWokenCandidate(c *candidate) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	session := r.plugins[c.pluginID]
	if session == nil || !session.plugin.Activated() {
		return errors.New("handler generation changed during wake")
	}
	matched := slices.ContainsFunc(session.plugin.Routes(), func(route *pb.RouteDescriptor) bool { return proto.Equal(route, c.route) })
	if snapshot, ok := r.snapshots[c.pluginID]; ok {
		matched = matched && snapshot.generationID == session.caller.GenerationID && slices.ContainsFunc(snapshot.routes, func(route *pb.RouteDescriptor) bool { return proto.Equal(route, c.route) })
	} else if c.committed {
		matched = false
	}
	if c.names != nil {
		names := r.commands.names[c.pluginID][c.route.GetRouteId()]
		matched = matched && slices.EqualFunc(names, c.names, func(a, b []string) bool { return slices.Equal(a, b) })
	}
	if !matched {
		return errors.New("handler route changed during wake")
	}
	c.pluginSession = session
	c.generationID = session.caller.GenerationID
	c.committed = r.snapshots[c.pluginID].committed
	c.catalog, c.locale = session.plugin.Messages(), session.plugin.DefaultLocale()
	return nil
}

// CallContinuation 向原 Session 重发 Handler，使用独立期限，结果不参与事件传播。
func (r *Router) CallContinuation(ctx context.Context, inv *Invocation, continuationOf uint64, deadline time.Time) (wire.Response, error) {
	r.mu.Lock()
	current := r.current(inv.candidate)
	r.mu.Unlock()
	if !current {
		r.metrics.Add(inv.PluginID, "event", "offline")
		return wire.Response{}, errors.New("plugin Session is no longer active")
	}

	request := proto.CloneOf(inv.request)
	request.ContinuationOf = proto.Uint64(continuationOf)
	encoded, err := proto.Marshal(request)
	if err != nil {
		return wire.Response{}, fmt.Errorf("encode continuation request: %w", err)
	}

	next := &Invocation{ProfileID: inv.ProfileID, Root: inv.Root, Depth: inv.Depth, PluginID: inv.PluginID, Event: request.Event, DefaultTarget: proto.CloneOf(inv.DefaultTarget), Chain: slices.Clone(inv.Chain), Scopes: slices.Clone(inv.Scopes), SendForbidden: inv.SendForbidden, RouteID: inv.RouteID, Continuation: true, candidate: inv.candidate, request: request}
	next.dispatch, next.OnWait, next.OnWaitMatch = inv.dispatch, inv.OnWait, inv.OnWaitMatch
	next.Definitions = inv.Definitions
	defer next.Begin()()
	key := inFlightKey{caller: inv.candidate.caller, eventID: inv.Event.GetEventId()}
	r.mu.Lock()
	if !r.current(inv.candidate) {
		r.mu.Unlock()
		r.metrics.Add(inv.PluginID, "event", "offline")
		return wire.Response{}, errors.New("plugin Session is no longer active")
	}
	r.inFlight[key]++
	r.mu.Unlock()
	defer r.finishCall(key)

	response, err := inv.candidate.plugin.Call(ctx, wire.Request{
		Target: inv.RouteID, Deadline: deadline, Attach: next,
		Payload: wire.Payload{Encoding: pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF, SchemaID: validate.SchemaID(request), SchemaVersion: handlerSchemaVersion, Bytes: encoded},
	})
	r.countCall(inv.PluginID, response, err)
	r.recordOutcome(ctx, next, response, err)

	if r.continuations != nil {
		r.continuations.Finished(next, err == nil && response.Err == nil)
	}

	if err == nil && response.Err == nil {
		outcome, decodeErr := decodeOutcome(response.Payload)
		mode := inv.candidate.route.GetCommand().GetHandlerMode()
		if inv.candidate.route.GetKind() == pb.RouteKind_ROUTE_KIND_EVENT {
			mode = inv.candidate.route.GetEvent().GetHandlerMode()
		}
		if decodeErr == nil && outcome.GetMatched() && mode == pb.HandlerMode_HANDLER_MODE_AUTO_REPLY && len(outcome.GetChain().GetSegments()) != 0 {
			r.sendReply(ctx, inv.candidate, next.Event, outcome.Chain, next)
		}
	}

	return response, err
}

// countCall 按调用的最终错误码更新事件计数。
func (r *Router) countCall(pluginID string, response wire.Response, err error) {
	code := response.Err.GetCode()
	if err != nil {
		code = wire.CodeOf(err)
	}
	switch code {
	case pb.ErrorCode_ERROR_CODE_CANCELLED, pb.ErrorCode_ERROR_CODE_DEADLINE_EXCEEDED, pb.ErrorCode_ERROR_CODE_UNAVAILABLE:
		r.metrics.Add(pluginID, "event", "cancelled")
	case pb.ErrorCode_ERROR_CODE_RESOURCE_EXHAUSTED:
		r.metrics.Add(pluginID, "event", "dropped_budget")
	}
}

// finishCall 归还一次在途调用引用，并在最后一次结束时删除身份关联。
func (r *Router) finishCall(key inFlightKey) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.inFlight[key]--
	if r.inFlight[key] == 0 {
		delete(r.inFlight, key)
	}
}

// decodeOutcome 校验 HandlerOutcome 的 Protobuf 契约并解码结果。
func decodeOutcome(payload wire.Payload) (*pb.HandlerOutcome, error) {
	outcome := &pb.HandlerOutcome{}
	if payload.Encoding != pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF || payload.SchemaID != validate.SchemaID(outcome) || payload.SchemaVersion != handlerSchemaVersion {
		return nil, errors.New("expected HandlerOutcome protobuf schema version 1")
	}
	if err := proto.Unmarshal(payload.Bytes, outcome); err != nil {
		return nil, fmt.Errorf("decode HandlerOutcome: %w", err)
	}
	return outcome, nil
}

// emptyOutcome 只识别未提供载荷的响应，已提供的元数据仍接受协议校验。
func emptyOutcome(p wire.Payload) bool {
	return p.Encoding == pb.PayloadEncoding_PAYLOAD_ENCODING_UNSPECIFIED && p.SchemaID == "" && p.SchemaVersion == 0 && len(p.Bytes) == 0
}
