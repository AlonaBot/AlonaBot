package sdk

import (
	"context"
	"encoding/json"
	"fmt"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/componentresources"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"github.com/AlonaBot/AlonaBot/sdk/config"
	eventapi "github.com/AlonaBot/AlonaBot/sdk/event"
	"github.com/AlonaBot/AlonaBot/sdk/internal/dbhook"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
	permissionapi "github.com/AlonaBot/AlonaBot/sdk/permission"
)

type migrationState = dbhook.State

type registrationScope = registry.State[*RPCContext, *SubscriptionContext, *TaskContext, *EventContext, *ContinuationContext, permissionapi.Permission]

type httpRegistrationState = registry.HTTPState

// Plugin collects the commands, event handlers, scheduled tasks and lifecycle
// callbacks of one plugin. Create it with [NewPlugin].
//
// # Registration
//
// Register everything before returning the Plugin from New; registering after
// the plugin has started panics. Most registration methods return a builder that
// takes further options and must end with exactly one call to its Handle method.
// Mistakes such as a missing Handle, a duplicate route or an invalid pattern are
// collected and reported together when the plugin starts.
//
// # Message routing
//
// A new message goes through these stages in order:
//
//  1. Commands, registered with [Plugin.Command] and [Plugin.Group].
//  2. Text matches: [Plugin.FullMatch], [Plugin.StartsWith], [Plugin.EndsWith],
//     [Plugin.Keyword] and [Plugin.Regex].
//  3. The message handlers of the Agent.
//  4. Catch-all routes, registered with [Plugin.Raw].
//  5. Other event handlers, registered with [Plugin.On].
//
// A message recognized as a command skips stages 2 and 4. A route can also end
// the processing of a message early.
//
// # Lifecycle
//
// [Plugin.OnConfigLoad], [Plugin.OnStart], [Plugin.OnReady] and
// [Plugin.OnActivated] run in this order on every start, [Plugin.OnSleep] and
// [Plugin.OnStop] on shutdown. Each callback can be registered once. See
// [Lifecycle callbacks].
//
// [Lifecycle callbacks]: https://alonabot.github.io/en/docs/advanced/hooks#lifecycle-callbacks
type Plugin struct {
	migrationState
	registrationScope
	httpRegistrationState
	commands        CommandGroup
	hooks           []*hookRoute
	events          eventRegistry
	services        serviceRegistry
	tools           []registry.ToolDeclaration
	subscriptions   subscriptionRegistry
	schedules       scheduleRegistry
	tasks           taskRegistry
	scope           pluginScope
	subs            []*SubPlugin
	jobSubPlugins   map[string]string
	onStart         func(context.Context) error
	onReady         func(context.Context) error
	onActivated     func(context.Context)
	onSleep         func(context.Context) error
	onStop          func(context.Context) error
	onConfigLoad    config.Loader
	onConfigChanged func(context.Context, config.Change) error
	callbacks       map[string]bool
	entry           string
	binding         componentresources.Binding     // set under the runtime lock; shared by the root plugin and its subplugins
	configState     atomic.Pointer[configSnapshot] // publishes base values, overrides and revision together
	configMu        sync.Mutex                     // serializes config and profile writes; reads use the snapshot
	configUpdates   map[string]*configUpdate
	running         atomic.Bool
	errs            []error
}

// Registrar is implemented by [*Plugin] and [*SubPlugin]. Packages such as rpc,
// tool, pubsub, button and task accept it to register typed handlers.
type Registrar interface {
	registry.Owner[*RPCContext, *SubscriptionContext, *TaskContext, *EventContext, *ContinuationContext, permissionapi.Permission]
}

type pluginScope struct {
	plugin   *Plugin
	subID    string
	commands *CommandGroup
}

type pluginContextKey struct{}

// NewPlugin returns an empty plugin, ready for registration.
//
//	func New() *sdk.Plugin {
//		p := sdk.NewPlugin()
//		p.Command("ping").Handle(func(c *sdk.CommandContext) error {
//			return c.Reply("pong")
//		})
//		return p
//	}
//
// Call it from the plugin package's exported New function and return a fresh
// Plugin each time. See [The New function].
//
// [The New function]: https://alonabot.github.io/en/docs/tutorial/project#the-new-function
func NewPlugin() *Plugin {
	pc, _, _, _ := runtime.Caller(1)
	pkgPath, _ := runtimeFunctionParts(runtime.FuncForPC(pc).Name())
	p := &Plugin{entry: pkgPath, callbacks: make(map[string]bool), jobSubPlugins: make(map[string]string)}
	p.commands.plugin = p
	p.events.plugin = p
	p.schedules.plugin = p
	p.scope = pluginScope{plugin: p, commands: &p.commands}
	p.registrationScope = p.sharedScope("")
	return p
}

// freeze closes registration for the plugin and its subplugins, and fixes the
// routes and migrations used by this run.
func (p *Plugin) freeze() {
	if p != nil {
		registry.FreezeHTTP(p)
		p.running.Store(true)
		dbhook.Freeze(p)
	}
}

// checkRegistration panics if the plugin is already running.
func (p *Plugin) checkRegistration() {
	if p.running.Load() {
		panic(registry.PluginRegistrationClosed)
	}
}

// callback records that a lifecycle callback was registered. A second registration
// adds an error that is reported at startup.
func (p *Plugin) callback(name string) {
	p.checkRegistration()
	if p.callbacks[name] {
		p.errs = append(p.errs, fmt.Errorf("%s registered twice", name))
	}
	p.callbacks[name] = true
}

// OnStart registers fn to run on every start, once the configuration and database
// are ready and before the plugin receives messages.
//
//	p.OnStart(func(ctx context.Context) error {
//		if p.Config().String("api_key") == "" {
//			return errors.New("api_key is required")
//		}
//		return nil
//	})
//
// Use it to validate configuration, load data and open connections. An error or a
// timeout makes the start fail; during an update, the previous version stays
// active.
//
// Sending messages is not possible yet. ctx ends when fn returns, so do not keep
// it for background work.
func (p *Plugin) OnStart(fn func(context.Context) error) { p.callback("OnStart"); p.onStart = fn }

// OnReady registers fn to run after [Plugin.OnStart], just before the plugin starts
// receiving messages.
//
//	var stop context.CancelFunc
//	p.OnReady(func(context.Context) error {
//		ctx, cancel := context.WithCancel(context.Background())
//		stop = cancel
//		go watch(ctx)
//		return nil
//	})
//	p.OnStop(func(context.Context) error {
//		stop()
//		return nil
//	})
//
// Use it to start background goroutines, and stop them in [Plugin.OnStop]. At this
// point an update is already committed, so an error does not restore the previous
// version.
//
// As in OnStart, sending messages is not possible yet and ctx ends when fn
// returns. See [Background goroutines].
//
// [Background goroutines]: https://alonabot.github.io/en/docs/advanced/hooks#background-goroutines
func (p *Plugin) OnReady(fn func(context.Context) error) { p.callback("OnReady"); p.onReady = fn }

// OnActivated registers fn to run in the background on every start, once the
// plugin receives messages and can call Core.
//
//	p.OnActivated(func(ctx context.Context) {
//		err := tool.SyncOperations(ctx, []tool.OperationSpec{
//			{Name: "delete_file", DefaultPolicy: tool.PolicyConfirm, Effect: tool.Destructive},
//		})
//		if err != nil {
//			slog.ErrorContext(ctx, "Failed to sync operations", "err", err)
//		}
//	})
//
// Use it for startup work that calls Core, which [Plugin.OnStart] and
// [Plugin.OnReady] cannot do yet. Handlers may already run at the same time.
//
// ctx is canceled when the plugin shuts down or loses its connection to Core.
// Shutdown then waits for fn to return, until the shutdown deadline, before it
// calls [Plugin.OnSleep] and [Plugin.OnStop].
func (p *Plugin) OnActivated(fn func(context.Context)) {
	p.callback("OnActivated")
	p.onActivated = fn
}

// OnSleep registers fn to run when an idle plugin is about to hibernate, before
// [Plugin.OnStop]. Any other shutdown skips it.
//
// Both callbacks share one deadline, carried by ctx. An error is logged and does
// not prevent hibernation. On wake-up, OnStart, OnReady and
// OnActivated run again.
func (p *Plugin) OnSleep(fn func(context.Context) error) { p.callback("OnSleep"); p.onSleep = fn }

// OnStop registers fn to run when the plugin shuts down.
//
//	p.OnStop(func(ctx context.Context) error {
//		client.CloseIdleConnections()
//		return nil
//	})
//
// Use it to stop background goroutines and close connections; the SDK closes the
// managed database itself. ctx carries the shutdown deadline, after which the SDK
// stops waiting for fn. An error is logged and shutdown continues.
func (p *Plugin) OnStop(fn func(context.Context) error) { p.callback("OnStop"); p.onStop = fn }

// OnConfigLoad registers fn to rewrite the stored configuration before the SDK
// fills in defaults and validates it, for example to rename an old field.
//
//	p.OnConfigLoad(func(ctx context.Context, raw json.RawMessage) (json.RawMessage, error) {
//		var values map[string]json.RawMessage
//		if err := json.Unmarshal(raw, &values); err != nil {
//			return nil, err
//		}
//		if old, ok := values["max"]; ok { // renamed to "limit"
//			values["limit"] = old
//			delete(values, "max")
//		}
//		return json.Marshal(values)
//	})
//
// fn receives the complete configuration as a JSON object and returns the object
// to use instead. It can run many times on the same input, so it must be a pure
// transformation without side effects. An error rejects the configuration.
//
// [Plugin.Config] is not available inside fn.
func (p *Plugin) OnConfigLoad(fn func(context.Context, json.RawMessage) (json.RawMessage, error)) {
	p.callback("OnConfigLoad")
	p.onConfigLoad = fn
}

// Config returns the plugin's current base configuration, which is read-only.
//
//	limit := p.Config().Int("limit")
//
// It is available from [Plugin.OnStart] on and panics before that. Inside a
// handler, use the Config method of the handler's context instead: it also applies
// the overrides of the current chat's profile. See [Read values].
//
// [Read values]: https://alonabot.github.io/en/docs/tutorial/config#read-values
func (p *Plugin) Config() config.Values {
	snapshot := p.configState.Load()
	if snapshot == nil {
		panic("config is not prepared")
	}
	return snapshot.base
}

// ConfigRevision returns the revision of the configuration that [Plugin.Config]
// returns. Like Config, it panics before the configuration is ready.
func (p *Plugin) ConfigRevision() uint64 { p.Config(); return p.configState.Load().revision }

// OnConfigChanged registers fn to apply a configuration change without restarting
// the plugin.
//
//	var limit atomic.Int64
//	p.OnConfigChanged(func(ctx context.Context, change config.Change) error {
//		limit.Store(change.New.Int("limit"))
//		return nil
//	})
//
// It runs only when every changed field declares "reload": "hot" in
// plugin_config_schema.json; any other change restarts the plugin. A schema with
// hot fields requires this callback.
//
// Update running resources from the New values of the [config.Change].
// [Plugin.Config] returns them only after fn succeeds. If fn returns an error, the old configuration stays in
// effect, so fn must leave the old resources working. See
// [Apply changes without restarting].
//
// [Apply changes without restarting]: https://alonabot.github.io/en/docs/tutorial/config#apply-changes-without-restarting
func (p *Plugin) OnConfigChanged(fn func(context.Context, config.Change) error) {
	p.callback("OnConfigChanged")
	p.onConfigChanged = fn
}

// setConfig publishes the base configuration at the given revision, dropping earlier
// config operations and all profile overrides.
func (p *Plugin) setConfig(prepared config.Prepared, revision uint64) {
	p.configUpdates = nil
	p.configState.Store(&configSnapshot{base: prepared.Values, raw: prepared.JSON, revision: revision,
		values: map[string]config.Values{}, overrides: map[string]map[string]json.RawMessage{}})
}

// on starts an event route and records the subplugin that owns it.
func (r *pluginScope) on(routeID string, eventType eventapi.Type) *EventBuilder {
	b := r.plugin.events.On(routeID, eventType)
	b.route.subID = r.subID
	return b
}

// every starts an interval job and records the subplugin that owns it.
func (r *pluginScope) every(jobID string, d time.Duration) *IntervalBuilder {
	b := &IntervalBuilder{r.plugin.schedules.start(schedule{JobID: jobID, Interval: d}, true)}
	r.plugin.jobSubPlugins[jobID] = r.subID
	return b
}

// cron starts a cron job and records the subplugin that owns it.
func (r *pluginScope) cron(jobID, expr string) *CronBuilder {
	b := &CronBuilder{r.plugin.schedules.start(schedule{JobID: jobID, Cron: expr}, false)}
	r.plugin.jobSubPlugins[jobID] = r.subID
	return b
}

// regex starts a regular expression route in this scope.
func (r *pluginScope) regex(expr string) *RegexBuilder {
	return newRegexRoute(r.commands.text(&pb.CommandSpec{Match: pb.CommandMatch_COMMAND_MATCH_REGEX, Regex: expr}))
}

// keyword starts a substring match in this scope.
func (r *pluginScope) keyword(patterns ...string) *TextBuilder {
	return newTextRoute[*MessageContext](r.commands.text(&pb.CommandSpec{Match: pb.CommandMatch_COMMAND_MATCH_KEYWORD, Patterns: slices.Clone(patterns)}))
}

// startsWith starts a prefix match in this scope.
func (r *pluginScope) startsWith(patterns ...string) *TextBuilder {
	return newTextRoute[*MessageContext](r.commands.text(&pb.CommandSpec{Match: pb.CommandMatch_COMMAND_MATCH_STARTSWITH, Patterns: slices.Clone(patterns)}))
}

// endsWith starts a suffix match in this scope.
func (r *pluginScope) endsWith(patterns ...string) *TextBuilder {
	return newTextRoute[*MessageContext](r.commands.text(&pb.CommandSpec{Match: pb.CommandMatch_COMMAND_MATCH_ENDSWITH, Patterns: slices.Clone(patterns)}))
}

// fullMatch starts a full text match in this scope.
func (r *pluginScope) fullMatch(patterns ...string) *TextBuilder {
	return newTextRoute[*MessageContext](r.commands.text(&pb.CommandSpec{Match: pb.CommandMatch_COMMAND_MATCH_FULLMATCH, Patterns: slices.Clone(patterns)}))
}

// raw starts a catch-all route in this scope.
func (r *pluginScope) raw() *RawBuilder {
	return newRawRoute[*MessageContext](r.commands.text(&pb.CommandSpec{Match: pb.CommandMatch_COMMAND_MATCH_RAW}))
}

// Group returns the command group called name, whose commands share a path prefix
// and a default permission.
//
//	todo := p.Group("todo")
//	todo.Command("add").Handle(add)   // /todo add
//	todo.Command("list").Handle(list) // /todo list
//
// For example, p.Group("todo").Command("add") handles "/todo add". Calling Group
// again with the same name returns the same group.
func (r *Plugin) Group(name string) *CommandGroup { return r.scope.commands.Group(name) }

// Command starts registering a command that users call by its path.
//
//	// "/todo done 2" replies "Item 2 done."
//	p.Command("todo", "done").Handle(func(c *sdk.CommandContext, number int) error {
//		return c.Reply(fmt.Sprintf("Item %d done.", number))
//	})
//
// Each element of path is one case-sensitive word. The leading "/" is the command
// prefix configured for the chat and is not part of path.
//
// Handle accepts a function that takes a [*CommandContext] followed by the
// command's arguments, which Core parses according to their Go types. See
// [Argument binding] for the supported types.
//
// [Argument binding]: https://alonabot.github.io/en/docs/tutorial/commands#argument-binding
func (r *Plugin) Command(path ...string) *CommandBuilder { return r.scope.commands.Command(path...) }

// Regex starts registering a handler for messages whose text matches expr, in the
// syntax of package [regexp].
//
//	// "remind me in 10 minutes" replies "OK, in 10 minutes."
//	p.Regex(`^remind me in (\d+) minutes$`).Handle(func(c *sdk.RegexContext) error {
//		return c.Reply("OK, in " + c.Match()[1] + " minutes.")
//	})
//
// The match is unanchored: use ^ and $ to match the whole text, and (?i) to ignore
// case. In the handler, [RegexContext.Match] returns the full match followed by
// the captured groups. See [Regular expressions].
//
// [Regular expressions]: https://alonabot.github.io/en/docs/advanced/matching#regular-expressions
func (r *Plugin) Regex(expr string) *RegexBuilder {
	return r.scope.regex(expr)
}

// Keyword starts registering a handler for messages whose text contains any of
// patterns.
//
//	p.Keyword("good morning", "good night").IgnoreCase().Handle(func(c *sdk.MessageContext) error {
//		return c.Reply("You too!")
//	})
//
// The text of a message is all its text segments joined together, without trimming
// spaces. Matching is case-sensitive unless the builder's IgnoreCase is set. See
// [Match content].
//
// [Match content]: https://alonabot.github.io/en/docs/advanced/matching#match-content
func (r *Plugin) Keyword(patterns ...string) *TextBuilder {
	return r.scope.keyword(patterns...)
}

// StartsWith starts registering a handler for messages whose text starts with any of
// patterns.
//
//	p.StartsWith("translate ").Handle(translate)
//
// Text and case are handled as in [Plugin.Keyword].
func (r *Plugin) StartsWith(patterns ...string) *TextBuilder {
	return r.scope.startsWith(patterns...)
}

// EndsWith starts registering a handler for messages whose text ends with any of
// patterns.
//
//	p.EndsWith("?").Handle(answer)
//
// Text and case are handled as in [Plugin.Keyword].
func (r *Plugin) EndsWith(patterns ...string) *TextBuilder {
	return r.scope.endsWith(patterns...)
}

// FullMatch starts registering a handler for messages whose text equals any of
// patterns.
//
//	p.FullMatch("hi", "hello").IgnoreCase().Handle(greet)
//
// Text and case are handled as in [Plugin.Keyword].
func (r *Plugin) FullMatch(patterns ...string) *TextBuilder {
	return r.scope.fullMatch(patterns...)
}

// Raw starts registering a catch-all handler for messages that are not recognized
// as a command.
//
//	p.Raw().Handle(func(c *sdk.MessageContext) error {
//		slog.Info("unhandled message", "session", c.Session())
//		return nil
//	})
//
// It runs after text matches and the Agent, and only if none of them ended the
// processing of the message.
func (r *Plugin) Raw() *RawBuilder { return r.scope.raw() }

// On starts registering a handler for a platform event, such as a new member or an
// edited message. Package event defines the standard event types.
//
//	p.On(event.MemberJoined).Handle(func(c *sdk.EventContext, e *message.MemberPayload) error {
//		return c.Reply("Welcome!", message.Mention(e.MemberExternalUserID))
//	})
//
// Handle accepts a function that takes an [*EventContext], optionally followed by
// the payload of eventType.
//
// Two handlers for the same event need different route IDs, set with
// [EventBuilder.ID]; otherwise the plugin fails to start. See [Other events] for
// the payload of each event.
//
// [Other events]: https://alonabot.github.io/en/docs/advanced/matching#other-events
func (r *Plugin) On(eventType eventapi.Type) *EventBuilder {
	return r.scope.on("", eventType)
}

// Every starts registering a job that runs at a fixed interval.
//
//	p.Every("cleanup", time.Hour).Handle(func(c *sdk.TaskContext) error {
//		return kv.Delete(c, "cache")
//	})
//
// jobID identifies the job and must be unique within the plugin. d must be at least
// one second. See [Plugin.Cron] for how runs behave.
func (r *Plugin) Every(jobID string, d time.Duration) *IntervalBuilder {
	return r.scope.every(jobID, d)
}

// Cron starts registering a job that runs on a cron schedule.
//
//	// Every day at 9:00.
//	p.Cron("morning", "0 9 * * *").Timezone("Asia/Shanghai").Handle(func(c *sdk.TaskContext) error {
//		_, err := c.SendTo("telegram:-100123456", message.Text("Good morning!"))
//		return err
//	})
//
// jobID identifies the job and must be unique within the plugin. expr has five
// fields: minute, hour, day of month, month and day of week. Times are in UTC unless
// [CronBuilder.Timezone] sets another zone.
//
// A run is skipped while the previous one is still active, and runs missed while the
// plugin was stopped are not made up. A job has no current chat, so it sends with
// SendTo. See [Fixed tasks].
//
// [Fixed tasks]: https://alonabot.github.io/en/docs/advanced/schedule#fixed-tasks
func (r *Plugin) Cron(jobID, expr string) *CronBuilder {
	return r.scope.cron(jobID, expr)
}

// bindResources hands the resources of this start to the plugin and the registration
// scopes already created from it.
func (p *Plugin) bindResources(binding componentresources.Binding) { p.binding = binding }

// missingResources reports that the component was built without its resources and
// names the commands that generate them.
func missingResources(entry string) error {
	return fmt.Errorf("entry package %q has no registered resources; use alonabot build or alonabot run", entry)
}

// sharedScope returns the scope used by typed registration. It shares the root
// plugin's registries and records the owning subplugin.
func (p *Plugin) sharedScope(subID string) registrationScope {
	return registry.NewState(registry.Scope[*RPCContext, *SubscriptionContext, *TaskContext, *EventContext, *ContinuationContext, permissionapi.Permission]{
		ServiceScope: registry.ServiceScope[*RPCContext, permissionapi.Permission]{Plugin: p, Binding: &p.binding, SubID: subID, Services: &p.services, Check: p.checkRegistration},
		Tools:        &p.tools, Subscriptions: &p.subscriptions, Tasks: &p.tasks,
		TaskContext: func(c *TaskContext) (*pb.Event, *wire.Inbound) { return c.call.event, c.call.inbound },
		Button:      (&pluginScope{plugin: p, subID: subID}).buttonBuilder,
	})
}
