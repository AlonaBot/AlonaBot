package sdk

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/shared/componentresources"
	"github.com/AlonaBot/AlonaBot/internal/shared/inproc"
	"github.com/AlonaBot/AlonaBot/sdk/component"
	"github.com/AlonaBot/AlonaBot/sdk/config"
	"github.com/AlonaBot/AlonaBot/sdk/internal/dbhook"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
	"github.com/AlonaBot/AlonaBot/sdk/internal/session"
)

// migrationState gives Plugin the embedded methods dbhook uses to find its registered migrators.
type migrationState = dbhook.State

// httpRegistrationState gives Plugin the shared registry methods for HTTP routes.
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
//  4. Other message handlers, registered with [Plugin.OnMessage] or [Plugin.On].
//
// A recognized path command skips stage 2. Any route can stop propagation.
//
// # Lifecycle
//
// On a successful start, Core configuration is prepared with
// [Plugin.OnConfigLoad], then [Plugin.OnStart], [Plugin.OnReady] and
// [Plugin.OnActivated] run in that order. Idle shutdown runs [Plugin.OnSleep]
// before [Plugin.OnStop]. A startup failure can end the run without calling
// [Plugin.OnStop]. Register each callback at most once.
//
// See [Plugin project layout].
//
// [Plugin project layout]: https://alonabot.github.io/en/docs/tutorial/project
type Plugin struct {
	launchAccess
	migrationState
	httpRegistrationState
	commands        CommandGroup
	hooks           []*hookRoute
	events          eventRegistry
	services        serviceRegistry
	tools           []toolDeclaration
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
	onConfigLoad    func(context.Context, json.RawMessage) (json.RawMessage, error)
	onConfigChanged func(context.Context, config.Change) error
	callbacks       map[string]bool
	metadata        componentresources.Metadata
	binding         componentresources.Binding // set under the runtime lock; shared by the root plugin and its subplugins
	configSession   atomic.Pointer[session.Runtime]
	configState     configSnapshots // publishes base values, overrides and revision together
	configMu        sync.Mutex      // serializes config and profile writes; reads use the published state
	configUpdates   map[string]*configUpdate
	running         atomic.Bool
	errs            []error
}

type pluginScope struct {
	plugin   *Plugin
	subID    string
	commands *CommandGroup
}

type pluginContextKey struct{}

const (
	newPluginCaller   = 2                   // Skip pluginPackage and NewPlugin.
	embedPluginCaller = newPluginCaller + 1 // EmbedPlugin also goes through declarePlugin.
)

// EmbedPlugin declares read-only project files for [NewPlugin] in the calling package.
// Call it once in the same package that calls NewPlugin. Duplicate declarations
// return an error and keep the original binding. Standalone CLI builds use
// their packaged resources.
//
//	//go:embed plugin.yaml plugin_config_schema.json i18n assets pages
//	var files embed.FS
//
//	func init() {
//		if err := sdk.EmbedPlugin(files); err != nil {
//			panic(err)
//		}
//	}
//
// Include plugin.yaml and the optional files present in the project, including
// the directory named by pages.dir. The host reads the files on first use,
// only if neither a CLI binding nor explicit metadata was supplied.
// See [Plugin project layout].
//
// [Plugin project layout]: https://alonabot.github.io/en/docs/tutorial/project
func EmbedPlugin(files embed.FS) error {
	// Drop the reference at the call site so the linker can omit packaged files.
	if componentresources.StandaloneBuild {
		files = embed.FS{}
	}
	return declarePlugin(files)
}

// declarePlugin keeps caller identification outside the inlined EmbedPlugin.
func declarePlugin(files embed.FS) error {
	return componentresources.EmbedPlugin(pluginPackage(embedPluginCaller), files)
}

// pluginPackage identifies the package calling NewPlugin or EmbedPlugin.
func pluginPackage(skip int) string {
	pc, _, _, _ := runtime.Caller(skip)
	pkgPath, _ := inproc.RuntimeFunctionParts(runtime.FuncForPC(pc).Name())
	return pkgPath
}

// NewPlugin returns a plugin ready for registration, with optional build resources.
//
//	func New() *sdk.Plugin {
//		p := sdk.NewPlugin()
//		p.Command("ping").Handle(func(c *sdk.CommandContext) error {
//			return c.Reply("pong")
//		})
//		return p
//	}
//
// Call it from the plugin package's New function and return a fresh Plugin each
// time. Pass at most one Metadata value, for example
// sdk.NewPlugin(component.Metadata{ID: "alonabot-plugin-ping"}).
// CLI builds use the entry package's manifest, configuration schema and
// translations. CLI-built embedded apps also include assets and pages.dir.
// Ordinary Go hosts use explicit metadata, then [EmbedPlugin] files, and
// otherwise derive the identity from the caller's package.
// Startup reports invalid resources and registration. See [The New function].
//
// [The New function]: https://alonabot.github.io/en/docs/tutorial/project#the-new-function
func NewPlugin(metadata ...component.Metadata) *Plugin {
	pkgPath := pluginPackage(newPluginCaller)
	p := &Plugin{launchAccess: inproc.NewAccess[componentRunner](pkgPath), callbacks: make(map[string]bool), jobSubPlugins: make(map[string]string)}
	m, err := componentresources.Declaration(metadata, func(value component.Metadata) componentresources.Metadata {
		return componentresources.WithPrivateMetadata(value, componentresources.Metadata{
			ID: value.ID, Name: value.Name, Version: value.Version, ConfigSchema: value.ConfigSchema, I18n: value.I18n, Assets: value.Assets,
		})
	})
	p.metadata = m
	if err != nil {
		p.errs = append(p.errs, err)
	}
	p.commands.plugin = p
	p.schedules.plugin = p
	p.scope = pluginScope{plugin: p, commands: &p.commands}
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
// Use it to validate configuration and load data. An error or timeout fails
// startup before Core activates the candidate. Manage temporary resources
// within the callback. Open resources that rely on [Plugin.OnStop] in
// [Plugin.OnActivated].
//
// Use ctx for startup work only. It is canceled when the phase ends or its
// deadline expires. Calls that send messages require activation.
//
// See [Lifecycle callbacks].
//
// [Lifecycle callbacks]: https://alonabot.github.io/en/docs/advanced/hooks#lifecycle-callbacks
func (p *Plugin) OnStart(fn func(context.Context) error) { p.callback("OnStart"); p.onStart = fn }

// OnReady registers fn to run after [Plugin.OnStart], before the plugin becomes
// ready to receive messages.
//
//	p.OnReady(func(ctx context.Context) error {
//		return checkUpstream(ctx)
//	})
//
// Use fn for readiness checks. An error or a readiness timeout fails
// activation. During an update Core has already committed the candidate.
//
// ctx ends when the readiness phase finishes or its deadline expires. The SDK
// may still be acknowledging activation after fn returns. Clean up resources
// used by fn within the callback. Use [Plugin.OnActivated] for background
// work that sends messages or must be stopped by [Plugin.OnStop].
//
// See [Lifecycle callbacks].
//
// [Lifecycle callbacks]: https://alonabot.github.io/en/docs/advanced/hooks#lifecycle-callbacks
func (p *Plugin) OnReady(fn func(context.Context) error) { p.callback("OnReady"); p.onReady = fn }

// OnActivated registers fn to run in the background on every start, once the
// plugin receives messages and can call Core.
//
//	p.OnActivated(func(ctx context.Context) {
//		err := tool.SyncOperations(ctx, []tool.OperationSpec{
//			{Name: "delete_file", DefaultPolicy: tool.DefaultConfirm, Effect: tool.Destructive},
//		})
//		if err != nil {
//			slog.Error("Failed to sync operations", "err", err)
//		}
//	})
//
// Use it for startup work that calls Core, which [Plugin.OnStart] and
// [Plugin.OnReady] cannot do yet. Handlers may already run at the same time.
//
// ctx is canceled when the plugin shuts down or loses its connection to Core.
// Shutdown then waits for fn to return, until the shutdown deadline, before it
// calls [Plugin.OnSleep] and [Plugin.OnStop].
//
// See [Background goroutines].
//
// [Background goroutines]: https://alonabot.github.io/en/docs/advanced/hooks#lifecycle-callbacks
func (p *Plugin) OnActivated(fn func(context.Context)) {
	p.callback("OnActivated")
	p.onActivated = fn
}

// OnSleep registers fn to run before [Plugin.OnStop] during idle shutdown.
//
//	p.OnSleep(func(ctx context.Context) error {
//		return savePendingWork(ctx)
//	})
//
// Only a STOPPING with reason IDLE runs fn; other stop reasons run only
// [Plugin.OnStop]. Both callbacks share the stop deadline, carried by ctx, with
// no extra timeout. An error or panic is logged in full and shutdown continues;
// after the deadline the SDK stops waiting and closes the Session. A plugin can
// register this callback once.
//
// See [Lifecycle callbacks].
//
// [Lifecycle callbacks]: https://alonabot.github.io/en/docs/advanced/hooks#lifecycle-callbacks
func (p *Plugin) OnSleep(fn func(context.Context) error) { p.callback("OnSleep"); p.onSleep = fn }

// OnStop registers fn for the plugin Session's shutdown path.
//
//	p.OnStop(func(ctx context.Context) error {
//		client.CloseIdleConnections()
//		return nil
//	})
//
// The SDK enters that path when Core sends STOPPING or when the connection is
// lost after activation. Preparation or activation can fail before shutdown
// runs.
//
// Use fn to stop background goroutines and close connections. The SDK closes
// the managed database. ctx carries the shutdown deadline, after which the SDK
// stops waiting for fn. An error is logged and shutdown continues.
//
// See [Lifecycle callbacks].
//
// [Lifecycle callbacks]: https://alonabot.github.io/en/docs/advanced/hooks#lifecycle-callbacks
func (p *Plugin) OnStop(fn func(context.Context) error) { p.callback("OnStop"); p.onStop = fn }

// OnConfigLoad registers fn to inspect or rewrite stored configuration before the SDK
// fills in defaults and validates it.
//
// Rename a stored field before the SDK validates the configuration.
//
//	p.OnConfigLoad(func(_ context.Context, raw json.RawMessage) (json.RawMessage, error) {
//		var values map[string]json.RawMessage
//		if err := json.Unmarshal(raw, &values); err != nil {
//			return nil, err
//		}
//		if old, ok := values["max"]; ok {
//			values["limit"] = old
//			delete(values, "max")
//		}
//		return json.Marshal(values)
//	})
//
// Reject an inverted range when both bounds are supplied. The SDK fills in
// defaults after this callback.
//
//	p.OnConfigLoad(func(_ context.Context, raw json.RawMessage) (json.RawMessage, error) {
//		var fields struct{ Min, Max *int }
//		if err := json.Unmarshal(raw, &fields); err != nil {
//			return nil, err
//		}
//		if fields.Min != nil && fields.Max != nil && *fields.Min > *fields.Max {
//			return nil, errors.New("min must not exceed max")
//		}
//		return raw, nil
//	})
//
// fn receives the complete configuration as a JSON object and returns the object
// to use instead. It can run many times on the same input, so it must be a pure
// transformation without side effects. An error or a panic rejects the
// configuration. A rejected update leaves the plugin running with its current values.
//
// The rename in the example can change a candidate. On a normal resume, the
// final configuration after the callback and corrections must match the stored
// configuration. A change on resume fails with FAILED_PRECONDITION.
//
// Respond to ctx cancellation. The SDK discards results that arrive after
// cancellation or timeout.
//
// Use raw to read the candidate configuration. During startup the base
// configuration is not yet available. During a config update [Plugin.Config]
// still returns the currently active values.
//
// See [Invalid values].
//
// [Invalid values]: https://alonabot.github.io/en/docs/advanced/config#config-migration
func (p *Plugin) OnConfigLoad(fn func(context.Context, json.RawMessage) (json.RawMessage, error)) {
	p.callback("OnConfigLoad")
	p.onConfigLoad = fn
}

// Config returns the plugin's read-only configuration view for the optional target.
//
//	limit := p.Config().Int("limit")           // base configuration
//	provider := p.Config(c).String("provider") // active request's profile (same snapshot as c.Config())
//	other := p.Config("news").String("provider")
//
// Pass no arguments, nil, "", or "default" to read the base configuration. Pass a
// [context.Context] (such as a handler context or derived context) to read the
// active request's profile view, falling back to "default" outside requests.
// Pass a preset ID string to read that preset's merged view. Passing more
// than one argument or an unsupported type panics.
//
// It is available from [Plugin.OnStart] on and panics before that. See [Read values].
//
// [Read values]: https://alonabot.github.io/en/docs/tutorial/config#read-values
func (p *Plugin) Config(target ...any) config.Config {
	return p.configForTarget(target...)
}

// OnConfigChanged registers fn to apply a configuration change without restarting
// the plugin.
//
// Publish a new numeric limit to concurrent handlers.
//
//	var limit atomic.Int64
//	p.OnConfigChanged(func(_ context.Context, change config.Change) error {
//		limit.Store(change.New.Int("limit"))
//		return nil
//	})
//
// Replace your client only when its endpoint changes. Keep the old client if setup fails.
//
//	p.OnConfigChanged(func(ctx context.Context, change config.Change) error {
//		if change.Old.String("endpoint") == change.New.String("endpoint") {
//			return nil
//		}
//		return replaceClient(ctx, change.New.String("endpoint"))
//	})
//
// It runs only when every changed field declares "reload": "hot" in
// plugin_config_schema.json; any other change restarts the plugin. A schema with
// hot fields requires this callback.
//
// Update running resources from the New values of the [config.Change].
// [Plugin.Config] returns them only after fn succeeds. If fn returns an error, the old configuration stays in
// effect, so fn must leave the old resources working. On success the SDK
// publishes the base values, profile views, and revision together. Values read
// earlier keep their old contents. The component synchronizes its own caches,
// clients, and background work. See [Apply changes without restarting].
//
// [Apply changes without restarting]: https://alonabot.github.io/en/docs/tutorial/config#apply-changes-without-restarting
func (p *Plugin) OnConfigChanged(fn func(context.Context, config.Change) error) {
	p.callback("OnConfigChanged")
	p.onConfigChanged = fn
}

// every starts an interval job and records the subplugin that owns it.
func (r *pluginScope) every(jobID string, d time.Duration) *intervalBuilder {
	b := &intervalBuilder{r.plugin.schedules.start(schedule{JobID: jobID, Interval: d}, true)}
	r.plugin.jobSubPlugins[jobID] = r.subID
	return b
}

// cron starts a cron job and records the subplugin that owns it.
func (r *pluginScope) cron(jobID, expr string) *cronBuilder {
	b := &cronBuilder{r.plugin.schedules.start(schedule{JobID: jobID, Cron: expr}, false)}
	r.plugin.jobSubPlugins[jobID] = r.subID
	return b
}

// regex starts a regular expression route in this scope.
func (r *pluginScope) regex(expr string) *regexRoute {
	return newRegexRoute(r.commands.text(&pb.CommandSpec{Match: pb.CommandMatch_COMMAND_MATCH_REGEX, Regex: expr}))
}

// keyword starts a substring match in this scope.
func (r *pluginScope) keyword(patterns ...string) *textRoute[*MessageContext] {
	return newTextRoute[*MessageContext](r.commands.text(&pb.CommandSpec{Match: pb.CommandMatch_COMMAND_MATCH_KEYWORD, Patterns: slices.Clone(patterns)}))
}

// startsWith starts a prefix match in this scope.
func (r *pluginScope) startsWith(patterns ...string) *textRoute[*MessageContext] {
	return newTextRoute[*MessageContext](r.commands.text(&pb.CommandSpec{Match: pb.CommandMatch_COMMAND_MATCH_STARTSWITH, Patterns: slices.Clone(patterns)}))
}

// endsWith starts a suffix match in this scope.
func (r *pluginScope) endsWith(patterns ...string) *textRoute[*MessageContext] {
	return newTextRoute[*MessageContext](r.commands.text(&pb.CommandSpec{Match: pb.CommandMatch_COMMAND_MATCH_ENDSWITH, Patterns: slices.Clone(patterns)}))
}

// fullMatch starts a full text match in this scope.
func (r *pluginScope) fullMatch(patterns ...string) *textRoute[*MessageContext] {
	return newTextRoute[*MessageContext](r.commands.text(&pb.CommandSpec{Match: pb.CommandMatch_COMMAND_MATCH_FULLMATCH, Patterns: slices.Clone(patterns)}))
}

// Group returns the command group called name, whose commands share a path prefix
// and a default permission.
//
// Give related commands a common path.
//
//	todo := p.Group("todo")
//	todo.Command("add").Handle(func(c *sdk.CommandContext, text string) error { return c.Reply(text) }) // /todo add
//	todo.Command("list").Handle(func(c *sdk.CommandContext) error { return c.Reply("No entries yet.") }) // /todo list
//
// Set a permission for the group and override it on the help command.
//
//	admin := p.Group("moderate").Permission(permission.ChatAdmin)
//	admin.Command("clear").Handle(func(c *sdk.CommandContext) error {
//		return c.Reply("Nothing to clear.")
//	})
//	admin.Command("help").Permission(permission.Anyone).Handle(func(c *sdk.CommandContext) error {
//		return c.Reply("Try /moderate clear.")
//	})
//
// Calling Group again with the same name returns the same group.
//
// See [Command group permissions].
//
// [Command group permissions]: https://alonabot.github.io/en/docs/advanced/permissions#command-group-permissions
func (r *Plugin) Group(name string) *CommandGroup { return r.scope.commands.Group(name) }

// Command starts registering a command that users call by its path.
//
// Bind one typed argument and reply from the handler.
//
//	// "/todo done 2" replies "Item 2 done."
//	p.Command("todo", "done").Handle(func(c *sdk.CommandContext, number int) error {
//		return c.Reply(fmt.Sprintf("Item %d done.", number))
//	})
//
// Bind positional arguments and return the reply to the SDK.
//
//	// "/repeat ha 3" replies "hahaha".
//	p.Command("repeat").
//		Handle(func(c *sdk.CommandContext, word string, count int) (message.Content, error) {
//			if count < 1 || count > 5 {
//				return nil, errcode.InvalidArgument.New("count must be between 1 and 5")
//			}
//			return message.Text(strings.Repeat(word, count)), nil
//		})
//
// Use a default for an omitted count and a pointer to detect an omitted label.
//
//	type ListArgs struct {
//		Limit int     `default:"10"`
//		Label *string
//	}
//	// "/list" shows 10 items, and "/list 5 urgent" shows 5 tagged urgent.
//	p.Command("list").Handle(func(c *sdk.CommandContext, args ListArgs) error {
//		if args.Label == nil {
//			return c.Reply(fmt.Sprintf("Showing %d items.", args.Limit))
//		}
//		return c.Reply(fmt.Sprintf("Showing %d items tagged %s.", args.Limit, *args.Label))
//	})
//
// Pass the remaining text as one argument, give the command a shorter name,
// and restrict it to Core administrators.
//
//	// "/ann The server restarts at noon." passes the whole sentence as text.
//
//	type Announcement struct { Text string `arg:"text,raw"` }
//
//	p.Command("announce").Alias("ann").
//		Permission(permission.Admin).Handle(func(c *sdk.CommandContext, args Announcement) error {
//			return c.Reply(args.Text)
//		})
//
// Each element of path is one case-sensitive word. The leading "/" is the command
// prefix configured for the chat and is not part of path.
//
// Handle accepts a function that takes a [*CommandContext] followed by the
// command's arguments, which Core parses according to their Go types. See
// [Argument binding] for the supported types.
//
// [Argument binding]: https://alonabot.github.io/en/docs/tutorial/commands#argument-binding
func (r *Plugin) Command(path ...string) *commandRoute[*CommandContext] {
	return r.scope.commands.Command(path...)
}

// Regex starts registering a handler for messages whose text matches expr, in the
// syntax of package [regexp].
//
// Extract a duration from the matched message.
//
//	// "remind me in 10 minutes" replies "OK, in 10 minutes."
//	p.Regex(`^remind me in (\d+) minutes$`).Handle(func(c *sdk.RegexContext) error {
//		return c.Reply("OK, in " + c.Match()[1] + " minutes.")
//	})
//
// Run your follow-up handler in a continuation so it can wait for confirmation.
//
//	p.Regex(`^reserve (.+)$`).Continue().Handle(
//		func(c *sdk.ContinuationContext, match []string) error {
//			return confirmReservation(c, match[1])
//		},
//	)
//
// The match is unanchored: use ^ and $ to match the whole text, and (?i) to ignore
// case. In the handler, [RegexContext.Match] returns the full match followed by
// the captured groups.
// A regex route, even `.*`, runs in Core's text-match stage; a regexp checked
// inside an OnMessage Rule follows the event route order instead.
//
// See [Regular expressions].
//
// [Regular expressions]: https://alonabot.github.io/en/docs/advanced/matching#match-content
func (r *Plugin) Regex(expr string) *regexRoute {
	return r.scope.regex(expr)
}

// Keyword starts registering a handler for messages whose text contains any of
// patterns.
//
// Match a keyword without requiring exact capitalization and return an automatic reply.
//
//	p.Keyword("opening hours").IgnoreCase().
//		Handle(func(c *sdk.MessageContext) (message.Content, error) {
//			return message.Text("Open weekdays, 9 AM to 5 PM."), nil
//		})
//
// Respond to a keyword only when the message is addressed to the bot.
//
//	p.Keyword("status").Rule(rule.ToMe()).Handle(func(c *sdk.MessageContext) error {
//		return c.Reply("All systems operational.")
//	})
//
// The text of a message is all its text segments joined together, without trimming
// spaces. Matching is case-sensitive unless the builder's IgnoreCase is set.
//
// See [Match content].
//
// [Match content]: https://alonabot.github.io/en/docs/advanced/matching#match-content
func (r *Plugin) Keyword(patterns ...string) *textRoute[*MessageContext] {
	return r.scope.keyword(patterns...)
}

// StartsWith starts registering a handler for messages whose text starts with any of
// patterns.
//
//	p.StartsWith("translate ").Handle(func(c *sdk.MessageContext) error { return c.Reply(c.Text()) })
//
// Text and case are handled as in [Plugin.Keyword].
//
// See [Match content].
//
// [Match content]: https://alonabot.github.io/en/docs/advanced/matching#match-content
func (r *Plugin) StartsWith(patterns ...string) *textRoute[*MessageContext] {
	return r.scope.startsWith(patterns...)
}

// EndsWith starts registering a handler for messages whose text ends with any of
// patterns.
//
//	p.EndsWith("?").Handle(func(c *sdk.MessageContext) error {
//		return c.Reply("What would you like to know?")
//	})
//
// Text and case are handled as in [Plugin.Keyword].
//
// See [Match content].
//
// [Match content]: https://alonabot.github.io/en/docs/advanced/matching#match-content
func (r *Plugin) EndsWith(patterns ...string) *textRoute[*MessageContext] {
	return r.scope.endsWith(patterns...)
}

// FullMatch starts registering a handler for messages whose text equals any of
// patterns.
//
//	p.FullMatch("hi", "hello").IgnoreCase().Handle(func(c *sdk.MessageContext) error {
//		return c.Reply("Hello!")
//	})
//
// Text and case are handled as in [Plugin.Keyword].
//
// See [Match content].
//
// [Match content]: https://alonabot.github.io/en/docs/advanced/matching#match-content
func (r *Plugin) FullMatch(patterns ...string) *textRoute[*MessageContext] {
	return r.scope.fullMatch(patterns...)
}

// On starts registering a handler for a platform event, such as a new member or an
// edited message. Package event defines the standard event types.
//
// Read the typed payload to welcome the member who joined.
//
//	p.On(event.MemberJoined).Handle(func(c *sdk.EventContext, e *message.MemberPayload) error {
//		return c.Reply("Welcome!", message.Mention(e.MemberExternalUserID))
//	})
//
// Use a distinct route ID to count the same event without reading its payload.
//
//	p.On(event.MemberJoined).ID("count-joins").Handle(func(c *sdk.EventContext) error {
//		joins.Add(1)
//		return nil
//	})
//
// Handle accepts a function that takes an [*EventContext], optionally followed by
// the payload of event.
//
// Two handlers for the same event need different route IDs, set with
// ID on the builder. Duplicate route IDs fail registration.
//
// See [Other events].
//
// [Other events]: https://alonabot.github.io/en/docs/advanced/matching#chat-and-account-events
func (r *Plugin) On[P any](event eventSubscriber[P]) *conversationEventBuilder[*EventContext, P] {
	return newConversationEventBuilder[*EventContext, P](r.scope.on("", event))
}

// Every starts registering a job that runs at a fixed interval.
//
//	p.Every("cleanup", time.Hour).Handle(func(c *sdk.TaskContext) error {
//		return kv.Delete(c, "cache")
//	})
//
// jobID identifies the job and must be unique within the plugin. d must be at least
// one second. See [Plugin.Cron] for how runs behave.
//
// See [Fixed tasks].
//
// [Fixed tasks]: https://alonabot.github.io/en/docs/advanced/schedule#fixed-tasks
func (r *Plugin) Every(jobID string, d time.Duration) *intervalBuilder {
	return r.scope.every(jobID, d)
}

// Cron starts registering a job that runs on a cron schedule.
//
// Run your weekly maintenance handler on the default UTC schedule.
//
//	p.Cron("archive", "0 2 * * 1").Handle(func(c *sdk.TaskContext) error {
//		slog.Info("The weekly archive task started.")
//		return nil
//	})
//
// Send a reminder at 9 AM in the chat's local time zone.
//
//	p.Cron("morning", "0 9 * * *").Timezone("Asia/Shanghai").Handle(func(c *sdk.TaskContext) error {
//		_, err := c.SendTo("mybot:group:42", message.Text("Good morning!"))
//		return err
//	})
//
// jobID identifies the job and must be unique within the plugin. expr has five
// fields: minute, hour, day of month, month and day of week. Times are in UTC unless
// Timezone on the returned builder sets another zone.
//
// A run is skipped while the previous one is still active, and runs missed while the
// plugin was stopped are not made up. A job has no current chat, so it sends with
// SendTo. See [Fixed tasks].
//
// [Fixed tasks]: https://alonabot.github.io/en/docs/advanced/schedule#fixed-tasks
func (r *Plugin) Cron(jobID, expr string) *cronBuilder {
	return r.scope.cron(jobID, expr)
}

// bindResources hands the resources of this start to the plugin and the registration
// scopes already created from it.
func (p *Plugin) bindResources(binding componentresources.Binding) {
	if binding.Resources.InferSchemas {
		binding.Resources.ServiceSchemas = make(map[string][]byte)
	}
	p.binding = binding
}

// missingResources reports that the component was built without its resources and
// names the commands that generate them.
func missingResources(entry string) error {
	return fmt.Errorf("entry package %q has no registered resources; use alonabot build or alonabot run", entry)
}
