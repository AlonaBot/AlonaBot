// Package sdk registers and runs native Go plugins and adapters for AlonaBot.
//
// Export a New function that creates a fresh [Plugin] with [NewPlugin],
// registers its routes and callbacks, and returns it. The CLI generates the
// executable entry point, which calls [Run] to connect to Core and serve
// requests until shutdown. See [Plugin project layout].
//
// # Package overview
//
// [Plugin] owns registration. [SubPlugin] groups related routes and
// [CommandGroup] shares command paths and permissions.
//
// [CommandContext] and [EventContext] expose incoming chats and events.
// [RPCContext], [AgentHookContext] and [ToolContext] expose the direct caller
// and any inherited chat identity. RPC handlers return results to the caller
// for delivery. Agent hooks and observers receive [AgentHookContext].
// Use these context values while the callback is running. For Core
// calls in startup background work, use [Plugin.OnActivated].
//
// A command can use Reply to send immediately or return [message.Content]
// for Core to send after explicit sends. [CommandContext.Stream] sends
// incremental text. [Plugin.Every] and [Plugin.Cron] register jobs that Core
// triggers. [RunAdapter] is the entry point for standalone adapters.
//
// [Plugin project layout]: https://alonabot.github.io/en/docs/tutorial/project
package sdk

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/AlonaBot/AlonaBot/contracts/i18n"
	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/componentresources"
	"github.com/AlonaBot/AlonaBot/internal/inproc"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"github.com/AlonaBot/AlonaBot/sdk/config"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/internal/convert"
	"github.com/AlonaBot/AlonaBot/sdk/internal/dbhook"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

// Error carries a public error code and a message suitable for callers.
type Error = errcode.Error

// invocation owns one call's state, shared by its callback context views.
type invocation struct {
	plugin          *Plugin
	subID           string
	profileID       string          // selected profile ID; empty selects the base configuration
	config          config.Config   // complete configuration snapshot for this invocation
	ctx             context.Context // context carrying the invocation lifetime and component
	propagationMu   sync.Mutex      // serializes the final propagation snapshot with StopPropagation
	stopped         bool            // latched during the call and guarded by propagationMu
	active          atomic.Bool     // cleared on return to prevent further use of the parent call
	inbound         *wire.Inbound
	caller          string      // direct caller of a service or tool, as reported by Core
	reentrant       bool        // true if this plugin already appears in the call ancestry
	actor           *pb.Actor   // trusted actor inherited by calls without an event
	defaultTarget   *pb.Target  // trusted chat target inherited by calls without an event
	chatType        pb.ChatType // trusted chat type inherited by calls without an event
	commandConsumed bool        // whether Core's command stage consumed the message
	event           *pb.Event
	eventOnce       sync.Once
	publicEvent     *message.Event
	match           []string               // whole regex match followed by its captures
	autoReply       bool                   // whether the handler returns content for automatic reply
	continuations   *continuationFunctions // callback table owned by this Session
	continuation    bool
	inHandler       bool       // enables Continue after all rules have passed
	continueMu      sync.Mutex // serializes the one-time continuation request
	continued       bool
}

// Context returns the lifetime and deadline context for the call.
func (c *invocation) Context() context.Context { return c.ctx }

// CommandConsumed reports whether Core's command stage consumed the message.
func (c *invocation) CommandConsumed() bool { return c.commandConsumed }

// Event converts and caches the incoming event for this call.
func (c *invocation) Event() *message.Event {
	c.eventOnce.Do(func() { c.publicEvent = convert.EventFromProto(c.event) })
	return c.publicEvent
}

// User returns the actor's adapter-qualified user ID, or an empty string if unavailable.
func (c *invocation) User() string {
	actor := c.actor
	adapterID := c.defaultTarget.GetAdapterId()
	if c.event != nil {
		actor = c.event.Actor
		adapterID = c.event.GetAdapterId()
	}
	if actor == nil || (c.event == nil && c.defaultTarget == nil) {
		return ""
	}
	return message.UID(adapterID, actor.ExternalUserId)
}

// Session returns the default chat's SID, or an empty string if there is no chat.
func (c *invocation) Session() string {
	return convert.SessionFromProto(c.target())
}

// Instance returns the default target's adapter instance ID, or an empty string.
func (c *invocation) Instance() string { return c.target().GetAdapterInstanceId() }

// AdapterID returns the platform ID of the trusted target's adapter, or an empty string without a target.
func (c *invocation) AdapterID() string { return c.target().GetAdapterId() }

// target uses the event's target if there is an event, otherwise the inherited default target.
func (c *invocation) target() *pb.Target {
	target := c.defaultTarget
	if c.event != nil {
		target = c.event.Target
	}
	return target
}

// Reply sends text and optional segments to the default chat using the configured reply behavior.
func (c *invocation) Reply(text string, more ...message.Segment) error {
	chain := append(message.Chain{message.Text(text)}, more...)
	_, err := c.send(chain, registry.SendOptions{ReplyConfig: true})
	return err
}

// Logger adds trace, route, call and any subplugin identity to the component logger.
func (c *invocation) Logger() *slog.Logger {
	logger := registry.ComponentLogger(c.ctx).With("trace_id", hex.EncodeToString(c.inbound.TraceID), "route_id", c.inbound.Target, "call_id", c.inbound.CallID)
	if c.subID != "" {
		logger = logger.With("sub_plugin", c.subID)
	}
	return registry.BindCallLogger(logger)
}

// StopPropagation latches the stop decision while the call is active, even if the handler later fails.
func (c *invocation) StopPropagation() {
	c.propagationMu.Lock()
	defer c.propagationMu.Unlock()
	if c.active.Load() {
		c.stopped = true
	}
}

// send delivers content to the default chat and preserves any partial result.
func (c *invocation) send(m message.Content, options registry.SendOptions) (*message.SendResult, error) {
	if !c.active.Load() {
		return nil, errcode.FailedPrecondition.New("handler context has expired")
	}
	if c.target() == nil {
		return nil, errcode.NoDefaultTarget.New("no default target")
	}
	return registry.CallSend(c.ctx, nil, m, c.inbound, c.target(), options)
}

// sendTo delivers content to the specified chat with the handler's parent invocation.
func (c *invocation) sendTo(sid string, m message.Content, options registry.SendOptions) (*message.SendResult, error) {
	if !c.active.Load() {
		return nil, errcode.FailedPrecondition.New("handler context has expired")
	}
	target, err := convert.TargetToProto(sid)
	if err != nil {
		return nil, err
	}
	return registry.CallSend(c.ctx, target, m, c.inbound, c.target(), options)
}

// Run connects a standalone plugin to Core and serves requests until shutdown.
//
//	if err := sdk.Run(New()); err != nil {
//		log.Fatal(err)
//	}
//
// Pass the fresh plugin returned by New after registration. Run returns an
// error for a nil plugin, missing CLI build resources, a startup failure or an
// unexpected disconnect. Run configures the default slog logger to emit JSON
// to stderr, filtered by the level set by Core.
//
// See [Plugin project layout].
//
// [Plugin project layout]: https://alonabot.github.io/en/docs/tutorial/project
func Run(root *Plugin) error {
	if root == nil {
		return errors.New("plugin is nil")
	}
	binding, ok := componentresources.Standalone()
	if !ok {
		return missingResources(inproc.PluginEntry(root))
	}
	return runProcess(root, binding)
}

// runProcess reads the standalone launch environment and starts root with its bound resources.
func runProcess(root *Plugin, binding componentresources.Binding) error {
	setupLogging()
	l, err := readLaunch()
	if err != nil {
		return err
	}
	return run(root, l, binding)
}

// run holds the runtime lock while the plugin registers, serves and releases its runtime resources.
func run(root *Plugin, l launch, binding componentresources.Binding) (err error) {
	// 1. Take the runtime lock before running any user callbacks so two processes cannot use the same runtime.
	lock, err := acquireRuntimeLock(l.runtimeLockPath)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, lock.Unlock()) }()
	l.runtime = newComponentSession(l.inProcess)
	defer func() { err = errors.Join(err, l.runtime.close()) }()

	// 2. Bind build resources and freeze registration before collecting routes and their schemas.
	root.bindResources(binding)
	root.freeze()
	reg, err := collect(root)
	if err != nil {
		return err
	}
	l.serviceSchemas = root.binding.Resources.ServiceSchemas
	l.inferSchemas = binding.Resources.InferSchemas
	l.entryPackage = binding.Entry

	// 3. Negotiate with Core and prepare and activate the Session before serving requests.
	l.http = newHTTPListener(reg.HTTP, l.runtime)
	defer func() { l.closeHTTP(time.Now().Add(onStopBudget)) }()
	conn, err := dial(l)
	if err != nil {
		return err
	}
	defer conn.Close()
	ack, err := clientHandshake(conn, l)
	if err != nil {
		return err
	}
	l.runtime.configure(l, ack, string(manifest.RolePlugin))
	if _, err := prepare(conn, l, ack, root, reg); err != nil {
		return err
	}
	sess, a, err := activate(conn, l, ack, root, reg)
	if err != nil {
		return err
	}
	return serve(sess, a) // returns an error after shutdown when the connection is lost
}

// registration holds the collected declarations for one plugin Session.
type registration struct {
	plugin        *Plugin
	subPlugins    map[string]string
	Commands      []command
	Events        []eventRoute
	HTTP          []registry.HTTPRoute
	Schedules     []schedule
	services      []serviceRoute
	tools         []toolRoute
	subscriptions []subscriptionRoute
	hooks         []hookRoute
	tasks         []taskRoute
	messages      *i18n.Catalog // parsed during collection and read for the lifetime of the Session
}

// collect gathers and validates the root plugin's declarations and reports all registration errors together.
func collect(root *Plugin) (*registration, error) {
	if root == nil {
		return nil, errors.New("plugin is nil")
	}

	// 1. Collect component and subplugin declarations and accumulate errors from every registrar.
	cmds, events, jobs := &root.commands, &root.events, &root.schedules
	routes, httpErr := registry.CollectHTTP(root)
	jobs.collect()
	cmds.collect()
	events.seen = make(map[string]bool)
	for _, command := range cmds.commands {
		events.seen[commandRouteID(command)] = true
	}
	events.collect()
	reg := &registration{plugin: root, subPlugins: make(map[string]string), Commands: cmds.commands, Events: events.events, HTTP: routes, Schedules: jobs.jobs}
	errs := slices.Concat(root.errs, cmds.errs, events.errs, jobs.errs)
	errs = append(errs, root.binding.Resources.Err)
	errs = append(errs, httpErr, root.checkSubPlugins(), dbhook.Validate(root), collectServices(root, reg), collectSubscriptions(root, reg), collectI18n(root, reg))
	errs = append(errs, collectTools(root, reg))
	errs = append(errs, collectHooks(root, reg))
	errs = append(errs, collectTasks(root, reg))

	// 2. Check route IDs across registrars and record ownership for subplugin configuration.
	seen := make(map[string]bool)
	for _, route := range buildRegister(reg, "{}", nil).GetRoutes() {
		id := route.GetRouteId()
		if seen[id] {
			errs = append(errs, fmt.Errorf("route %q registered twice; use .ID to distinguish routes", id))
		}
		seen[id] = true
	}
	for _, c := range reg.Commands {
		reg.subPlugins[commandRouteID(c)] = c.subID
	}
	for _, e := range reg.Events {
		reg.subPlugins[e.RouteID] = e.subID
	}
	for _, job := range reg.Schedules {
		reg.subPlugins[scheduleRoutePrefix+job.JobID] = root.jobSubPlugins[job.JobID]
	}
	if err := errors.Join(errs...); err != nil {
		return nil, fmt.Errorf("invalid plugin registration: %w", err)
	}
	return reg, nil
}

// Config returns the complete plugin configuration selected at the start of this call.
func (c *invocation) Config() config.Config { return c.config }

// handlerParamNames looks up inferred parameter names in the CLI-generated resources.
func handlerParamNames(g componentresources.Resources, handler any) []string {
	if len(g.ParamNames) == 0 {
		return nil
	}
	fn := runtime.FuncForPC(reflect.ValueOf(handler).Pointer())
	packagePath, function := runtimeFunctionParts(handlerFunctionName(fn.Name()))
	if names, ok := g.ParamNames[packagePath+function]; ok {
		return names
	}
	// Standalone main symbols use the main prefix. Tests can use the full import path.
	if names, ok := g.ParamNames["main"+function]; ok {
		return names
	}
	file, line := fn.FileLine(fn.Entry())
	suffix := fmt.Sprintf(":%s:%d", filepath.Base(file), line)
	if names, ok := g.ParamNames[packagePath+suffix]; ok {
		return names
	}
	return g.ParamNames["main"+suffix]
}

// runtimeFunctionParts splits a runtime symbol into its decoded package path and original function suffix.
func runtimeFunctionParts(name string) (pkgPath, function string) {
	start := strings.LastIndexByte(name, '/') + 1
	end := start + strings.IndexByte(name[start:], '.')
	// Go escapes only the package path. Keep the function suffix intact for declaration lookups.
	pkgPath, _ = url.PathUnescape(name[:end])
	return pkgPath, name[end:]
}

// handlerFunctionName removes generic arguments and method-value suffixes to match the source declaration key.
func handlerFunctionName(name string) string {
	name = strings.TrimSuffix(name, "-fm")
	if !strings.ContainsRune(name, '[') {
		return name
	}
	var out strings.Builder
	depth := 0
	for _, char := range name {
		switch char {
		case '[':
			depth++
		case ']':
			depth--
		default:
			if depth == 0 {
				out.WriteRune(char)
			}
		}
	}
	return out.String()
}
