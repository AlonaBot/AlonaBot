package sdk

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/message"
	permissionapi "github.com/AlonaBot/AlonaBot/sdk/permission"
	"google.golang.org/protobuf/proto"
)

// UserID carries the external user ID of a parsed command argument.
type UserID string

// command holds a command after registration has been collected.
type command struct {
	availableWhen func(*AvailabilityContext) (bool, error)
	Path          []string       // case-sensitive full path, including group prefixes
	Aliases       [][]string     // absolute alias paths, without group prefixes
	Priority      int32          // lower values run first; defaults to zero
	Handler       any            // callback validated during collection
	mode          pb.HandlerMode // reply mode derived from the callback signature
	structure     reflect.Type   // value type of struct arguments, or nil for positional arguments

	permission   permissionapi.Permission
	subID        string
	rules        []Rule          // rules run in registration order before the handler
	routeID      string          // text match or catch-all route ID, filled during collection if omitted
	spec         *pb.CommandSpec // command description validated for registration
	continuation bool
}

// CommandGroup shares a command path prefix and a default permission.
// Pass bound methods explicitly as handlers. Subgroups share the plugin's conflict index.
// Text matches, regexes, Raw routes and events register on the [Plugin] or
// [SubPlugin] and do not inherit the group permission; set Permission on them
// explicitly.
type CommandGroup struct {
	plugin     *Plugin
	subID      string
	parent     *CommandGroup
	groups     map[string]*CommandGroup
	permission *permissionapi.Permission
	builders   []*commandBuilder
	prefix     []string          // path prefix shared by the group's commands
	commands   []command         // commands in registration order
	errs       []error           // errors accumulated during collection
	seen       map[string]string // maps paths and aliases to route IDs; created on first use
	routeIDs   map[string]bool   // tracks path-derived route IDs across groups
}

type routeOptions struct {
	aliases    [][]string
	priority   int32
	names      []string
	argsSet    bool // distinguishes omitted Args from explicit Args(), which struct arguments reject
	optional   []optionalArgument
	raw        bool
	usageMode  pb.UsageMode
	usageKey   string
	ignoreCase bool
}

type optionalArgument struct {
	name     string
	defaults []string
}

// Group returns a child group with one more command path component.
//
//	p.Group("notes").Group("admin").Command("list").Handle(func(c *sdk.CommandContext) error {
//		return c.Reply("No entries yet.")
//	})
//
// Calls with the same name on this group reuse the child. An invalid resulting
// command path is reported when the plugin collects registration.
func (r *CommandGroup) Group(name string) *CommandGroup {
	r.plugin.checkRegistration()
	if r.groups == nil {
		r.groups = make(map[string]*CommandGroup)
	}
	if r.groups[name] == nil {
		r.groups[name] = &CommandGroup{plugin: r.plugin, subID: r.subID, parent: r, prefix: append(slices.Clone(r.prefix), name)}
	}
	return r.groups[name]
}

// Permission sets the default permission for commands in this group and its child groups.
//
//	notes := p.Group("notes")
//	notes.Permission(permission.Admin).Command("clear").Handle(func(c *sdk.CommandContext) error {
//		return c.Reply("Nothing to clear.")
//	})
//
// Registration uses the closest group with an explicit default unless the
// command sets its own permission. An explicit permission.Anyone clears
// the requirement.
//
// See [Command group permissions].
//
// [Command group permissions]: https://alonabot.github.io/en/docs/advanced/permissions#command-group-permissions
func (r *CommandGroup) Permission(p permissionapi.Permission) *CommandGroup {
	r.plugin.checkRegistration()
	r.permission = &p
	return r
}

// resolvePermission returns the explicit route permission or the nearest group default.
func (r *CommandGroup) resolvePermission(explicit *permissionapi.Permission) *permissionapi.Permission {
	for group := r; explicit == nil && group != nil; group = group.parent {
		explicit = group.permission
	}
	return explicit
}

// owner returns the root command registry shared by every group.
func (r *CommandGroup) owner() *CommandGroup {
	return &r.plugin.commands
}

// Command registers a command relative to the group's path.
//
//	notes.Command("add").Handle(func(c *sdk.CommandContext, text string) error {
//		return c.Reply(text)
//	})
//
// The handler determines the command parameters. Run reports invalid paths
// and signatures when collecting the registration.
func (r *CommandGroup) Command(path ...string) *CommandBuilder {
	return newCommandRoute[*CommandContext](r.start(command{Path: append(slices.Clone(r.prefix), path...), spec: &pb.CommandSpec{Match: pb.CommandMatch_COMMAND_MATCH_PATH}}, len(path) == 0))
}

// text starts a route registration with the supplied text match specification.
func (r *CommandGroup) text(spec *pb.CommandSpec) *commandBuilder {
	return r.start(command{spec: spec}, false)
}

// start adds a builder for c to the root registry, recording the owning subplugin.
func (r *CommandGroup) start(c command, invalid bool) *commandBuilder {
	r.plugin.checkRegistration()
	c.subID = r.subID
	b := &commandBuilder{registry: r, command: c, invalid: invalid, options: routeOptions{usageMode: pb.UsageMode_USAGE_MODE_DEFAULT}}
	r.owner().builders = append(r.owner().builders, b)
	return b
}

// commandBuilder accumulates one route declaration until Handle; collection validates it.
type commandBuilder struct {
	registry    *CommandGroup
	command     command
	options     routeOptions
	permission  *permissionapi.Permission
	handles     int
	afterHandle bool
	invalid     bool
	idSet       bool // an explicit empty ID is rejected during collection
}

// touch checks that registration is open and records changes made after Handle.
func (b *commandBuilder) touch() {
	b.registry.plugin.checkRegistration()
	if b.handles != 0 {
		b.afterHandle = true
	}
}

// ID sets the stable route ID for a text match or catch-all route.
func (b *commandBuilder) ID(routeID string) *commandBuilder {
	b.touch()
	b.command.routeID = routeID
	b.idSet = true
	return b
}

// Alias adds a full alternative path without the group prefix.
func (b *commandBuilder) Alias(path ...string) *commandBuilder {
	b.touch()
	b.options.aliases = append(b.options.aliases, slices.Clone(path))
	return b
}

// Args replaces the positional parameter names.
func (b *commandBuilder) Args(names ...string) *commandBuilder {
	b.touch()
	b.options.names = slices.Clone(names)
	b.options.argsSet = true
	return b
}

// Optional records an optional parameter and its optional string default.
func (b *commandBuilder) Optional(name string, def ...string) *commandBuilder {
	b.touch()
	b.options.optional = append(b.options.optional, optionalArgument{name: name, defaults: slices.Clone(def)})
	return b
}

// RawTail keeps the final parameter's input text unparsed.
func (b *commandBuilder) RawTail() *commandBuilder { b.touch(); b.options.raw = true; return b }

// Description records the English description. An empty string clears it.
func (b *commandBuilder) Description(text string) *commandBuilder {
	b.touch()
	b.command.spec.Description = nil
	if text != "" {
		b.command.spec.Description = &text
	}
	return b
}

// Menu opts a top-level path into platform menus without changing its permission.
func (b *commandBuilder) Menu() *commandBuilder {
	b.touch()
	b.command.spec.Menu = true
	return b
}

// UsageKey selects a translation key for the invalid-arguments reply.
func (b *commandBuilder) UsageKey(key string) *commandBuilder {
	b.touch()
	b.options.usageMode = pb.UsageMode_USAGE_MODE_CUSTOM
	b.options.usageKey = key
	return b
}

// noUsage disables the usage reply for invalid arguments.
func (b *commandBuilder) noUsage() *commandBuilder {
	b.touch()
	b.options.usageMode = pb.UsageMode_USAGE_MODE_SILENT
	b.options.usageKey = ""
	return b
}

// IgnoreCase applies Unicode case folding during matching.
func (b *commandBuilder) IgnoreCase() *commandBuilder {
	b.touch()
	b.options.ignoreCase = true
	return b
}

// Priority sets the route priority. Lower values run earlier.
func (b *commandBuilder) Priority(p int32) *commandBuilder {
	b.touch()
	b.options.priority = p
	return b
}

// Permission overrides the command group's permission for this route.
func (b *commandBuilder) Permission(p permissionapi.Permission) *commandBuilder {
	b.touch()
	b.permission = &p
	return b
}

// Handle supplies the callback whose signature is checked during collection.
func (b *commandBuilder) Handle(handler any) {
	b.registry.plugin.checkRegistration()
	b.handles++
	b.command.Handler = handler
}

// Rule appends predicates in the order they are evaluated before the handler.
func (b *commandBuilder) Rule(rules ...Rule) *commandBuilder {
	b.touch()
	b.command.rules = append(b.command.rules, rules...)
	return b
}

// Continue delegates the entire callback to a separate continuation and lets the original invocation propagate.
func (b *commandBuilder) Continue() *commandBuilder {
	b.touch()
	b.command.continuation = true
	return b
}

// collect rebuilds the route set and records registration errors. The route permission takes precedence over the closest group default, then User.
func (r *CommandGroup) collect() {
	r.commands = nil
	r.errs = nil
	r.seen = nil
	r.routeIDs = nil

	for _, b := range r.builders {
		// 1. Resolve the route ID and reject incomplete or invalid builder sequences.
		c := b.command
		if c.spec.GetMatch() != pb.CommandMatch_COMMAND_MATCH_PATH && !b.idSet {
			c.routeID = defaultCommandRouteID(c.spec)
		}
		invalidID := b.idSet && (c.spec.GetMatch() == pb.CommandMatch_COMMAND_MATCH_PATH || c.routeID == "" || strings.HasPrefix(c.routeID, commandRoutePrefix) || strings.HasPrefix(c.routeID, buttonRoutePrefix))
		id := commandRouteID(c)
		if c.spec.GetDynamicAvailability() && c.availableWhen == nil {
			r.errs = append(r.errs, invalidCommand("route %q requires a non-nil AvailableWhen callback", id))
			continue
		}
		if b.invalid || invalidID || b.handles != 1 || b.afterHandle {
			r.errs = append(r.errs, invalidCommand("route %q (path %q) has invalid path/route_id or Handle sequence", id, strings.Join(c.Path, " ")))
			continue
		}

		// 2. Use the nearest explicit permission or require a trusted actor by default.
		p := b.registry.resolvePermission(b.permission)
		if p == nil {
			p = &permissionapi.User
		}
		if err := checkPermission(*p); err != nil {
			r.errs = append(r.errs, invalidCommand("route %q: %v", id, err))
			continue
		}
		c.permission = *p

		// 3. Freeze the predicate order before validating and recording the command.
		if err := checkRules(c.rules); err != nil {
			r.errs = append(r.errs, invalidCommand("route %q: %v", id, err))
			continue
		}
		c.rules = slices.Clone(c.rules)
		r.register(c, b.options)
	}
}

// register derives the command parameters from the handler signature and records a route or a registration error.
func (r *CommandGroup) register(c command, options routeOptions) {
	// 1. Infer path command parameters. Match handlers have a typed signature.
	pathCommand := c.spec.GetMatch() == pb.CommandMatch_COMMAND_MATCH_PATH
	mode := pb.HandlerMode_HANDLER_MODE_MANUAL
	var structure reflect.Type
	var params []*pb.CommandParam
	var err error
	switch {
	case pathCommand:
		mode, structure, params, err = checkHandler(c.Handler, c.continuation)
	case reflect.ValueOf(c.Handler).IsNil():
		err = fmt.Errorf("handler must be a non-nil function, got %T", c.Handler)
	case reflect.TypeOf(c.Handler).NumOut() == 2:
		mode = pb.HandlerMode_HANDLER_MODE_AUTO_REPLY
	}
	if err != nil {
		r.errs = append(r.errs, invalidCommand("command %q: %v", commandRouteID(c), err))
		return
	}
	c.mode, c.structure = mode, structure
	c.Aliases, c.Priority = options.aliases, options.priority
	spec := proto.Clone(c.spec).(*pb.CommandSpec)
	c.spec = spec
	if structure != nil && (options.argsSet || len(options.optional) != 0 || options.raw) {
		r.errs = append(r.errs, invalidCommand("command %q uses struct parameters with Args, Optional or RawTail", commandRouteID(c)))
		return
	}
	spec.Path, spec.HandlerMode = c.Path, mode
	spec.UsageMode, spec.UsageKey, spec.IgnoreCase = options.usageMode, options.usageKey, options.ignoreCase
	spec.Params = params
	if pathCommand && !options.argsSet && structure == nil {
		options.names = handlerParamNames(r.plugin.binding.Resources, c.Handler)
	}
	if options.argsSet && len(options.names) != len(params) {
		r.errs = append(r.errs, invalidCommand("command %q has %d argument names for %d parameters", commandRouteID(c), len(options.names), len(params)))
		return
	}
	if len(options.names) > len(params) {
		r.errs = append(r.errs, invalidCommand("command %q has more argument names than parameters", commandRouteID(c)))
		return
	}
	for i, name := range options.names {
		if options.argsSet || name != "" {
			spec.Params[i].Name = name
		}
	}
	for _, optional := range options.optional {
		if len(optional.defaults) > 1 {
			r.errs = append(r.errs, invalidCommand("parameter %q has more than one default", optional.name))
			return
		}
		found := false
		for _, param := range spec.Params {
			if param.Name != optional.name {
				continue
			}
			found = true
			param.Required = false
			param.DefaultValue = nil
			if len(optional.defaults) == 1 {
				value := optional.defaults[0]
				param.DefaultValue = &value
			}
		}
		if !found {
			if r.plugin.binding.Resources.InferSchemas && !options.argsSet {
				r.errs = append(r.errs, invalidCommand("command %q has no inferred parameter %q; declare names with .Args(...)", commandRouteID(c), optional.name))
				return
			}
			r.errs = append(r.errs, invalidCommand("command %q has no parameter %q", commandRouteID(c), optional.name))
			return
		}
	}
	if options.raw {
		if len(spec.Params) == 0 {
			r.errs = append(r.errs, invalidCommand("command %q has no parameter for RawTail", commandRouteID(c)))
			return
		}
		spec.Params[len(spec.Params)-1].Raw = true
	}
	for _, path := range c.Aliases {
		spec.Aliases = append(spec.Aliases, &pb.CommandAlias{Path: path})
	}
	if spec.GetMatch() != pb.CommandMatch_COMMAND_MATCH_PATH && len(c.Aliases) != 0 {
		r.errs = append(r.errs, invalidCommand("text or raw route %q cannot declare aliases", commandRouteID(c)))
		return
	}

	// 2. Validate the assembled declaration against the same REGISTER rules Core uses.
	if err := validate.Register(&pb.Register{CandidateConfigJson: "{}", Routes: []*pb.RouteDescriptor{{
		RouteId: commandRouteID(c), Kind: pb.RouteKind_ROUTE_KIND_COMMAND, Spec: &pb.RouteDescriptor_Command{Command: spec},
	}}}); err != nil {
		if structure != nil {
			fields := make([]string, len(params))
			for i, param := range params {
				fields[i] = fmt.Sprintf("%s (arg %q)", structure.Field(i).Name, param.Name)
			}
			err = fmt.Errorf("struct fields [%s]: %w", strings.Join(fields, ", "), err)
		}
		r.errs = append(r.errs, err)
		return
	}
	r.add(c)
}

// defaultCommandRouteID derives the route ID from the match mode and its expression or text patterns.
func defaultCommandRouteID(spec *pb.CommandSpec) string {
	switch spec.GetMatch() {
	case pb.CommandMatch_COMMAND_MATCH_REGEX:
		return "regex:" + spec.GetRegex()
	case pb.CommandMatch_COMMAND_MATCH_RAW:
		return "raw"
	default:
		category := strings.TrimPrefix(strings.ToLower(spec.GetMatch().String()), "command_match_")
		return category + ":" + strings.Join(spec.GetPatterns(), "|")
	}
}

// invalidCommand returns an InvalidArgument error for the registration failure.
func invalidCommand(format string, args ...any) *Error {
	return &Error{Code: errcode.InvalidArgument, Message: fmt.Sprintf(format, args...)}
}

// add records a validated command only if its route ID, path and aliases are available.
func (r *CommandGroup) add(c command) {
	// 1. Check all paths and aliases before recording any of them.
	var paths [][]string
	if c.spec.GetMatch() == pb.CommandMatch_COMMAND_MATCH_PATH {
		paths = append([][]string{c.Path}, c.Aliases...)
	}
	pending := make(map[string]bool, len(paths))
	id := commandRouteID(c)
	for _, path := range paths {
		key := strings.Join(path, " ")
		if previous, exists := r.seen[key]; exists {
			r.errs = append(r.errs, invalidCommand("command path %q conflicts between routes %q and %q", key, previous, id))
			return
		}
		pending[key] = true
	}
	if r.routeIDs[id] {
		r.errs = append(r.errs, invalidCommand("route %q registered twice; use .ID to distinguish routes", id))
		return
	}

	// 2. Publish the command and its names to the shared conflict index after every check passes.
	if r.seen == nil {
		r.seen = make(map[string]string)
	}
	if r.routeIDs == nil {
		r.routeIDs = make(map[string]bool)
	}
	for key := range pending {
		r.seen[key] = id
	}
	r.routeIDs[id] = true
	r.commands = append(r.commands, c)
}

// Handler signature checks share these context and result types.
var (
	commandContextType      = reflect.TypeFor[*CommandContext]()
	continuationContextType = reflect.TypeFor[*ContinuationContext]()
	errorType               = reflect.TypeOf((*error)(nil)).Elem()
	contentType             = reflect.TypeFor[message.Content]()
)

// schedule holds one Core-triggered job with either an interval or a cron expression.
type schedule struct {
	JobID    string                   // stable job ID within the plugin
	Interval time.Duration            // fixed interval; zero selects Cron
	Cron     string                   // five-field expression; empty selects Interval
	Timezone string                   // IANA time zone; empty selects UTC
	Handler  func(*TaskContext) error // runs on each trigger
}

// IntervalBuilder registers a job triggered at a fixed interval.
type IntervalBuilder struct{ *scheduleBuilder }

var _ Builder[func(*TaskContext) error] = (*IntervalBuilder)(nil)

// CronBuilder registers a job triggered by a five-field cron expression.
type CronBuilder struct{ *scheduleBuilder }

var _ Builder[func(*TaskContext) error] = (*CronBuilder)(nil)

// scheduleBuilder holds registration and validation state for interval and cron jobs.
type scheduleBuilder struct {
	registry    *scheduleRegistry
	schedule    schedule
	every       bool
	handles     int
	afterHandle bool
}

// Timezone sets the IANA time zone for the cron expression. An empty name uses UTC.
//
//	p.Cron("morning", "0 9 * * *").Timezone("Asia/Shanghai").Handle(func(c *sdk.TaskContext) error {
//		c.Logger().Info("The morning task started.")
//		return nil
//	})
func (b *CronBuilder) Timezone(name string) *CronBuilder {
	b.registry.plugin.checkRegistration()
	if b.handles != 0 {
		b.afterHandle = true
	}
	b.schedule.Timezone = name
	return b
}

// Handle registers the handler for each scheduled trigger.
//
//	p.Every("cleanup", time.Hour).Handle(func(c *sdk.TaskContext) error {
//		c.Logger().Info("Cleanup started.")
//		return nil
//	})
//
// Run rejects a missing, repeated, or nil handler.
func (b *scheduleBuilder) Handle(fn func(*TaskContext) error) {
	b.registry.plugin.checkRegistration()
	b.handles++
	b.schedule.Handler = fn
}

// scheduleRegistry holds jobs until Run collects the registration.
type scheduleRegistry struct {
	plugin   *Plugin
	builders []*scheduleBuilder
	jobs     []schedule
	errs     []error
}

// start adds one schedule to the plugin's pending registrations.
func (r *scheduleRegistry) start(job schedule, every bool) *scheduleBuilder {
	r.plugin.checkRegistration()
	b := &scheduleBuilder{registry: r, schedule: job, every: every}
	r.builders = append(r.builders, b)
	return b
}

// collect clears the previous results and validates the current schedule builders.
func (r *scheduleRegistry) collect() {
	r.jobs, r.errs = nil, nil
	for _, b := range r.builders {
		s := b.schedule
		switch {
		case b.handles != 1 || b.afterHandle:
			r.errs = append(r.errs, fmt.Errorf("route %q has invalid Handle sequence", scheduleRoutePrefix+s.JobID))
		case b.every && s.Interval < time.Second:
			r.errs = append(r.errs, fmt.Errorf("interval %[2]s of job %[1]s is less than 1s", s.JobID, s.Interval))
		case !b.every && len(strings.Fields(s.Cron)) != 5:
			r.errs = append(r.errs, fmt.Errorf("cron expression %[2]q of job %[1]s does not have five fields", s.JobID, s.Cron))
		default:
			r.add(s)
		}
	}
}

// add records a uniquely named job with a valid handler or accumulates a registration error.
func (r *scheduleRegistry) add(s schedule) {
	switch {
	case s.JobID == "":
		r.errs = append(r.errs, fmt.Errorf("scheduled job is missing job_id"))
		return
	case s.Handler == nil:
		r.errs = append(r.errs, fmt.Errorf("handler for job %s is nil", s.JobID))
		return
	}
	for _, j := range r.jobs {
		if j.JobID == s.JobID {
			r.errs = append(r.errs, fmt.Errorf("job %s registered twice", s.JobID))
			return
		}
	}
	r.jobs = append(r.jobs, s)
}
