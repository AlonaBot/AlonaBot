package sdk

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/generated"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"github.com/AlonaBot/AlonaBot/sdk/config"
	eventapi "github.com/AlonaBot/AlonaBot/sdk/event"
	"github.com/AlonaBot/AlonaBot/sdk/internal/dbhook"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
	permissionapi "github.com/AlonaBot/AlonaBot/sdk/permission"
)

type migrationState = dbhook.State

type registrationScope = registry.State[*ServiceContext, *SubscriptionContext, *TaskContext, *EventContext, *ContinuationContext, permissionapi.Permission]

// Plugin 持有一次构造的路由、配置、生成资源和生命周期回调。
// Run 开始后登记状态固定；每次 NewPlugin 返回独立的对象。
type Plugin struct {
	migrationState
	registrationScope
	commands        CommandGroup
	hooks           []*hookRoute
	events          eventRegistry
	services        serviceRegistry
	tools           []registry.ToolDeclaration
	subscriptions   subscriptionRegistry
	http            httpRegistry
	schedules       scheduleRegistry
	tasks           taskRegistry
	scope           pluginScope
	subs            []*SubPlugin
	jobSubPlugins   map[string]string
	onStart         func(context.Context) error
	onReady         func(context.Context) error
	onSleep         func(context.Context) error
	onStop          func(context.Context) error
	onConfigLoad    config.Loader
	onConfigChanged func(context.Context, config.Change) error
	callbacks       map[string]bool
	resources       *generated.Resources           // Adapter 的配置对象沿用 Adapter 入口资源。
	configState     atomic.Pointer[configSnapshot] // 基础值、覆盖与修订一次发布。
	configMu        sync.Mutex                     // 串行化配置与 Profile 写入，读取通过快照完成。
	configUpdates   map[string]*configUpdate
	running         atomic.Bool
	errs            []error
}

// Registrar 约束类型化服务、工具、订阅、按钮和任务只能登记到插件或子插件。
type Registrar interface {
	registry.Owner[*ServiceContext, *SubscriptionContext, *TaskContext, *EventContext, *ContinuationContext, permissionapi.Permission]
}

type pluginScope struct {
	plugin   *Plugin
	subID    string
	commands *CommandGroup
}

type pluginContextKey struct{}

// NewPlugin 创建一个独立的插件对象。
func NewPlugin() *Plugin {
	pc, _, _, _ := runtime.Caller(1)
	pkgPath, _ := runtimeFunctionParts(runtime.FuncForPC(pc).Name())
	p := &Plugin{callbacks: make(map[string]bool), jobSubPlugins: make(map[string]string)}
	generated.SetEntry(p, pkgPath)
	p.commands.plugin = p
	p.events.plugin = p
	p.http.plugin = p
	p.schedules.plugin = p
	p.scope = pluginScope{plugin: p, commands: &p.commands}
	p.registrationScope = p.sharedScope("")
	return p
}

func (p *Plugin) freeze() {
	if p != nil {
		p.running.Store(true)
		dbhook.Freeze(p)
	}
}

func (p *Plugin) checkRegistration() {
	if p.running.Load() {
		panic("plugin registration is closed after Run starts")
	}
}

func (p *Plugin) callback(name string) {
	p.checkRegistration()
	if p.callbacks[name] {
		p.errs = append(p.errs, fmt.Errorf("%s registered twice", name))
	}
	p.callbacks[name] = true
}

// OnStart 登记配置及数据库准备完成后、REGISTER 之前执行的回调。
func (p *Plugin) OnStart(fn func(context.Context) error) { p.callback("OnStart"); p.onStart = fn }

// OnReady 登记 ACTIVATE 后、ACTIVATED 之前执行的回调。
func (p *Plugin) OnReady(fn func(context.Context) error) { p.callback("OnReady"); p.onReady = fn }

// OnSleep 登记 IDLE 停止时先于 OnStop 执行的回调，共享停止截止。
func (p *Plugin) OnSleep(fn func(context.Context) error) { p.callback("OnSleep"); p.onSleep = fn }

// OnStop 登记停止预算内执行的资源关闭回调。
func (p *Plugin) OnStop(fn func(context.Context) error) { p.callback("OnStop"); p.onStop = fn }

// OnConfigLoad 登记补值与校正之前执行的纯配置变换。
func (p *Plugin) OnConfigLoad(fn func(context.Context, json.RawMessage) (json.RawMessage, error)) {
	p.callback("OnConfigLoad")
	p.onConfigLoad = fn
}

// Config 返回整个插件的只读配置；准备完成前读取会 panic。
func (p *Plugin) Config() config.Values {
	snapshot := p.configState.Load()
	if snapshot == nil {
		panic("config is not prepared")
	}
	return snapshot.base
}

// ConfigRevision 返回当前基础配置的有效修订。
func (p *Plugin) ConfigRevision() uint64 { p.Config(); return p.configState.Load().revision }

// OnConfigChanged 登记热更新回调；报错时组件须保留旧运行态，成功后 SDK 发布新快照。
func (p *Plugin) OnConfigChanged(fn func(context.Context, config.Change) error) {
	p.callback("OnConfigChanged")
	p.onConfigChanged = fn
}

func (p *Plugin) setConfig(prepared config.Prepared, revision uint64) {
	p.configUpdates = nil
	p.configState.Store(&configSnapshot{base: prepared.Values, raw: prepared.JSON, revision: revision,
		values: map[string]config.Values{}, overrides: map[string]map[string]json.RawMessage{}})
}

// on 开始登记事件路由，并记录所属子插件。
func (r *pluginScope) on(routeID string, eventType eventapi.Type) *EventBuilder {
	b := r.plugin.events.On(routeID, eventType)
	b.route.subID = r.subID
	return b
}

func (r *pluginScope) every(jobID string, d time.Duration) *ScheduleBuilder {
	b := r.plugin.schedules.Every(jobID, d)
	r.plugin.jobSubPlugins[jobID] = r.subID
	return b
}

func (r *pluginScope) cron(jobID, expr string) *ScheduleBuilder {
	b := r.plugin.schedules.Cron(jobID, expr)
	r.plugin.jobSubPlugins[jobID] = r.subID
	return b
}

// Group 返回本作用域下共享路径与权限的命令组。
func (r *Plugin) Group(name string) *CommandGroup { return r.scope.commands.Group(name) }

// Command 开始登记相对于本作用域路径的命令。
func (r *Plugin) Command(path ...string) *CommandBuilder { return r.scope.commands.Command(path...) }

// Regex 开始登记 Go regexp 文本匹配。
func (r *Plugin) Regex(expr string) *RegexBuilder {
	return r.scope.commands.Regex(expr)
}

// Keyword 开始登记包含文本匹配。
func (r *Plugin) Keyword(patterns ...string) *TextBuilder {
	return r.scope.commands.Keyword(patterns...)
}

// StartsWith 开始登记开头文本匹配。
func (r *Plugin) StartsWith(patterns ...string) *TextBuilder {
	return r.scope.commands.StartsWith(patterns...)
}

// EndsWith 开始登记结尾文本匹配。
func (r *Plugin) EndsWith(patterns ...string) *TextBuilder {
	return r.scope.commands.EndsWith(patterns...)
}

// FullMatch 开始登记完整文本匹配。
func (r *Plugin) FullMatch(patterns ...string) *TextBuilder {
	return r.scope.commands.FullMatch(patterns...)
}

// Raw 开始登记原始消息路由。
func (r *Plugin) Raw() *RawBuilder { return r.scope.commands.Raw() }

// On 开始登记事件路由。
func (r *Plugin) On(eventType eventapi.Type) *EventBuilder {
	return r.scope.on("", eventType)
}

// Route 开始构建 method+path 的 HTTP 路由。
func (r *Plugin) Route(method, path string) *RouteBuilder {
	return r.scope.plugin.http.Route(method, path)
}

// Every 开始构建固定间隔任务。
func (r *Plugin) Every(jobID string, d time.Duration) *ScheduleBuilder {
	return r.scope.every(jobID, d)
}

// Cron 开始构建五字段 cron 任务。
func (r *Plugin) Cron(jobID, expr string) *ScheduleBuilder {
	return r.scope.cron(jobID, expr)
}

func entryPackage(p *Plugin) string {
	pkgPath, _ := generated.Entry(p)
	return pkgPath
}

func generatedFor(p *Plugin) generated.Resources {
	if p.resources != nil {
		return *p.resources
	}
	r, _ := generated.Lookup(p, entryPackage(p))
	return r
}

func componentResources(component any) (generated.Resources, string, bool) {
	pkgPath, ok := generated.Entry(component)
	if !ok {
		typ := reflect.TypeOf(component)
		if typ.Kind() == reflect.Pointer {
			typ = typ.Elem()
		}
		pkgPath = typ.PkgPath()
	}
	r, ok := generated.Lookup(component, pkgPath)
	return r, pkgPath, ok
}

func requireResources(component any) error {
	_, pkgPath, ok := componentResources(component)
	if !ok {
		return fmt.Errorf("entry package %q has no registered resources; use alonabot build or alonabot run", pkgPath)
	}
	return nil
}

// sharedScope 生成类型化登记器的作用域，沿用根插件的注册表并记录子插件归属。
func (p *Plugin) sharedScope(subID string) registrationScope {
	return registry.NewState(registry.Scope[*ServiceContext, *SubscriptionContext, *TaskContext, *EventContext, *ContinuationContext, permissionapi.Permission]{
		ServiceScope: registry.ServiceScope[*ServiceContext, permissionapi.Permission]{Plugin: p, SubID: subID, Services: &p.services, Check: p.checkRegistration},
		Tools:        &p.tools, Subscriptions: &p.subscriptions, Tasks: &p.tasks,
		TaskContext: func(c *TaskContext) (*pb.Event, *wire.Inbound) { return c.call.event, c.call.inbound },
		Button:      (&pluginScope{plugin: p, subID: subID}).buttonBuilder,
	})
}
