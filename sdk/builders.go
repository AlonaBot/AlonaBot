package sdk

import (
	"context"
	"time"

	"github.com/AlonaBot/AlonaBot/sdk/config"
	"github.com/AlonaBot/AlonaBot/sdk/message"
	"github.com/AlonaBot/AlonaBot/sdk/options"
	permissionapi "github.com/AlonaBot/AlonaBot/sdk/permission"
	"github.com/AlonaBot/AlonaBot/sdk/web"
)

// Builder ends a registration with a handler of the required type.
type Builder[Handler any] interface{ Handle(handler Handler) }

// RouteBuilder shares the options available to message and conversation event routes.
// Self carries the concrete builder through a chain of options.
type RouteBuilder[Self any] interface {
	Permission(p permissionapi.Permission) Self
	Priority(p int32) Self
	Rule(rules ...Rule) Self
}

// Router registers commands and text matches on a plugin or subplugin.
type Router interface {
	Command(path ...string) *CommandBuilder
	Keyword(patterns ...string) *TextBuilder
	StartsWith(patterns ...string) *TextBuilder
	EndsWith(patterns ...string) *TextBuilder
	FullMatch(patterns ...string) *TextBuilder
	Regex(expr string) *RegexBuilder
	Raw() *RawBuilder
	Group(name string) *CommandGroup
}

// commandRouteContext identifies the context selected for a path command.
type commandRouteContext interface {
	*CommandContext | *ContinuationContext
}

// messageRouteContext identifies the context selected for a text or raw match.
type messageRouteContext interface {
	*MessageContext | *ContinuationContext
}

// matchHandler accepts either manual or automatic replies for one callback context.
type matchHandler[C any] interface {
	~func(C) error | ~func(C) (message.Content, error)
}

// regexContinuationHandler accepts manual and automatic replies, with optional submatches.
type regexContinuationHandler interface {
	~func(*ContinuationContext) error | ~func(*ContinuationContext) (message.Content, error) |
		~func(*ContinuationContext, []string) error | ~func(*ContinuationContext, []string) (message.Content, error)
}

// routeSettings shares the registration state and keeps chain options on the concrete builder.
type routeSettings[Self any] struct {
	state        *commandBuilder
	self         Self
	continuation bool
}

// bindRouteSettings binds options to the concrete builder and its selected callback context.
func bindRouteSettings[Self any](state *commandBuilder, self Self) routeSettings[Self] {
	return routeSettings[Self]{state: state, self: self, continuation: state.command.continuation}
}

// Permission overrides the inherited route permission.
//
//	b.Permission(permission.Admin)
//
// See [Permissions].
//
// [Permissions]: https://alonabot.github.io/en/docs/advanced/permissions#permissions
func (b *routeSettings[Self]) Permission(p permissionapi.Permission) Self {
	b.state.Permission(p)
	return b.self
}

// Priority orders routes within the same dispatch stage. Lower values run first.
//
//	b.Priority(-1)
//
// See [Processing order].
//
// [Processing order]: https://alonabot.github.io/en/docs/advanced/permissions#processing-order
func (b *routeSettings[Self]) Priority(p int32) Self {
	b.state.Priority(p)
	return b.self
}

// Rule appends conditions in call order. Every condition must match; evaluation
// stops at the first mismatch or error, and the error is returned unchanged.
//
//	b.Rule(rule.ToMe())
//
// See [Rules].
//
// [Rules]: https://alonabot.github.io/en/docs/advanced/permissions#rules
func (b *routeSettings[Self]) Rule(rules ...Rule) Self {
	b.state.Rule(rules...)
	return b.self
}

// handleMatch records a typed handler and rejects callbacks registered on a superseded builder.
func (b *routeSettings[Self]) handleMatch(handler any) {
	b.state.Handle(handler)
	b.state.invalid = b.state.invalid || b.continuation != b.state.command.continuation
}

// matchSettings shares the stable route ID option among text and raw routes.
type matchSettings[Self any] struct{ routeSettings[Self] }

// ID sets a route ID unique within the plugin. An empty value fails registration.
//
//	b.ID("greeting")
//
// See [Route IDs].
//
// [Route IDs]: https://alonabot.github.io/en/docs/advanced/matching#route-ids
func (b *matchSettings[Self]) ID(id string) Self {
	b.state.ID(id)
	return b.self
}

// CommandBuilder starts a path command with a [CommandContext] handler.
type CommandBuilder = commandRoute[*CommandContext]

// commandRoute registers a path command.
type commandRoute[C commandRouteContext] struct {
	routeSettings[*commandRoute[C]]
}

// AvailableWhen narrows access after Core checks the command's static policy.
// Core calls check with the trusted actor, target and profile when listing commands
// and again before dispatch. Return false to hide and deny the command. An error
// fails the entire list or denies dispatch. False hides the primary path and its
// aliases without changing which plugin owns a conflicting path. Dispatch
// checks again before binding arguments, by primary path or alias, and skips the
// handler when the command is unavailable or the check fails; return an [*Error]
// to give the caller a specific reason. Keep check read-only, reading state
// through c.User, c.Session, and the provider's current profile, and avoid
// calling command.List from it, which fails with a cycle error. Platform menus
// omit these commands even when they call Menu.
// command.List runs only AvailableWhen after static checks. Route rules filter
// events at dispatch time and do not affect which commands are listed.
//
//	p.Command("compact").Permission(permission.User).
//		AvailableWhen(func(c *sdk.AvailabilityContext) (bool, error) {
//			return c.IsPrivate() || c.Has(permission.ChatAdmin), nil
//		}).
//		Handle(func(c *sdk.CommandContext) error { return c.Reply("Compacted.") })
//
// See [Commands].
//
// [Commands]: https://alonabot.github.io/en/docs/tutorial/commands
func (b *commandRoute[C]) AvailableWhen(check func(*AvailabilityContext) (bool, error)) *commandRoute[C] {
	b.state.touch()
	b.state.command.spec.DynamicAvailability = true
	b.state.command.availableWhen = check
	return b
}

var (
	_ RouteBuilder[*CommandBuilder]                     = (*CommandBuilder)(nil)
	_ RouteBuilder[*commandRoute[*ContinuationContext]] = (*commandRoute[*ContinuationContext])(nil)
)

// newCommandRoute binds the builder to its registration.
func newCommandRoute[C commandRouteContext](state *commandBuilder) *commandRoute[C] {
	b := &commandRoute[C]{}
	b.routeSettings = bindRouteSettings(state, b)
	return b
}

// Continue registers the callback to run in a separate continuation.
//
//	p.Command("set").Continue().Handle(func(c *sdk.ContinuationContext, key string) error {
//		return c.Reply(key)
//	})
//
// See [Wait for the next message].
//
// [Wait for the next message]: https://alonabot.github.io/en/docs/tutorial/conversation#wait-for-the-next-message
func (b *commandRoute[C]) Continue() *commandRoute[*ContinuationContext] {
	b.state.Continue()
	return newCommandRoute[*ContinuationContext](b.state)
}

// Menu lists a single-word command in the platform menu without changing its permission.
//
//	p.Command("help").Menu().Handle(func(c *sdk.CommandContext) error {
//		return c.Reply("How can I help?")
//	})
//
// Telegram supports command menus.
//
// See [Platform command menus].
//
// [Platform command menus]: https://alonabot.github.io/en/docs/tutorial/commands#platform-command-menus
func (b *commandRoute[C]) Menu() *commandRoute[C] {
	b.state.Menu()
	return b
}

// Alias adds a complete alias path independent of the command group prefix.
//
//	p.Group("notes").Command("list").Alias("ls").Handle(func(c *sdk.CommandContext) error {
//		return c.Reply("No entries yet.")
//	})
//
// See [Command aliases].
//
// [Command aliases]: https://alonabot.github.io/en/docs/tutorial/commands#aliases
func (b *commandRoute[C]) Alias(path ...string) *commandRoute[C] {
	b.state.Alias(path...)
	return b
}

// Args sets the command parameter names in handler argument order.
//
//	p.Command("say").Args("text").Handle(func(c *sdk.CommandContext, text string) error {
//		return c.Reply(text)
//	})
//
// Run checks that the names match the handler signature.
//
// See [Argument binding].
//
// [Argument binding]: https://alonabot.github.io/en/docs/tutorial/commands#argument-binding
func (b *commandRoute[C]) Args(names ...string) *commandRoute[C] {
	b.state.Args(names...)
	return b
}

// Optional uses a supplied default or the zero value when the argument is omitted.
//
//	p.Command("count").Args("times").Optional("times", "1").
//		Handle(func(c *sdk.CommandContext, times int) error {
//			return c.Reply(strconv.Itoa(times))
//		})
//
// Run rejects an undeclared name, more than one default, or an invalid default.
func (b *commandRoute[C]) Optional(name string, def ...string) *commandRoute[C] {
	b.state.Optional(name, def...)
	return b
}

// RawTail passes the remaining text unchanged to the last parameter.
//
//	p.Command("say").RawTail().Handle(func(c *sdk.CommandContext, text string) error {
//		return c.Reply(text)
//	})
//
// Run requires the last parameter to accept raw text. command.List marks that
// parameter with command.Param.RawTail.
func (b *commandRoute[C]) RawTail() *commandRoute[C] {
	b.state.RawTail()
	return b
}

// Description sets English text for menus and help. An empty string removes it.
//
//	p.Command("help").Description("Show help").Handle(func(c *sdk.CommandContext) error {
//		return c.Reply("How can I help?")
//	})
//
// See [Command descriptions].
//
// [Command descriptions]: https://alonabot.github.io/en/docs/tutorial/commands#command-descriptions
func (b *commandRoute[C]) Description(text string) *commandRoute[C] {
	b.state.Description(text)
	return b
}

// UsageKey uses the given translation key for invalid command arguments.
//
//	p.Command("set").UsageKey("commands.set.usage").Handle(func(c *sdk.CommandContext, key string) error {
//		return c.Reply(key)
//	})
//
// key must exist in the component's translation catalog. For this example,
// include the following entry in i18n/en-US.json:
//
//	{"messages":{"commands.set.usage":"Usage: /set <key>"}}
func (b *commandRoute[C]) UsageKey(key string) *commandRoute[C] {
	b.state.UsageKey(key)
	return b
}

// NoUsage suppresses the usage reply when command arguments are invalid.
// Replies from the handler still work normally.
//
//	p.Command("set").NoUsage().Handle(func(c *sdk.CommandContext, key string) error {
//		return c.Reply(key)
//	})
func (b *commandRoute[C]) NoUsage() *commandRoute[C] {
	b.state.noUsage()
	return b
}

// Handle registers a path command callback and infers its arguments and reply mode.
//
//	p.Command("set").Handle(func(c *sdk.CommandContext, key string) error {
//		return c.Reply(key)
//	})
//
// Return error for a manual reply or (message.Content, error)
// for an automatic reply. Run reports invalid signatures and registration
// sequences. alonabot check and alonabot build report a wrong context type with
// its file and line. When the builder is stored in a variable before Handle,
// the build cannot tell whether Continue was called, so Handle accepts both
// [*CommandContext] and [*ContinuationContext] and startup registration reports
// the mismatch; write one chain to catch it at build time.
func (b *commandRoute[C]) Handle(handler any) { b.state.Handle(handler) }

// TextBuilder starts a keyword, prefix, suffix, or full match with a [MessageContext] handler.
type TextBuilder = textRoute[*MessageContext]

// textRoute registers a keyword, prefix, suffix, or full match.
type textRoute[C messageRouteContext] struct{ matchSettings[*textRoute[C]] }

var (
	_ RouteBuilder[*TextBuilder]                     = (*TextBuilder)(nil)
	_ RouteBuilder[*textRoute[*ContinuationContext]] = (*textRoute[*ContinuationContext])(nil)
)

// newTextRoute binds the builder to its registration.
func newTextRoute[C messageRouteContext](state *commandBuilder) *textRoute[C] {
	b := &textRoute[C]{}
	b.routeSettings = bindRouteSettings(state, b)
	return b
}

// Continue registers the callback to run in a separate continuation.
//
//	p.Keyword("hello").Continue().Handle(func(c *sdk.ContinuationContext) error {
//		return c.Reply("Hello!")
//	})
func (b *textRoute[C]) Continue() *textRoute[*ContinuationContext] {
	b.state.Continue()
	return newTextRoute[*ContinuationContext](b.state)
}

// IgnoreCase matches patterns using Unicode case folding.
//
//	p.Keyword("hello").IgnoreCase().Handle(func(c *sdk.MessageContext) error { return c.Reply("Hello!") })
func (b *textRoute[C]) IgnoreCase() *textRoute[C] {
	b.state.IgnoreCase()
	return b
}

// Handle registers a manual or automatic reply callback for a matching message.
//
//	p.Keyword("hello").Handle(func(c *sdk.MessageContext) error { return c.Reply("Hello!") })
//
// Run reports a missing, nil, or repeated handler during registration.
func (b *textRoute[C]) Handle[H matchHandler[C]](handler H) {
	b.handleMatch(handler)
}

// RawBuilder starts a message handler at the final command dispatch stage with a [MessageContext] handler.
type RawBuilder = rawRoute[*MessageContext]

// rawRoute registers a message handler at the final command dispatch stage.
type rawRoute[C messageRouteContext] struct{ matchSettings[*rawRoute[C]] }

var (
	_ RouteBuilder[*RawBuilder]                     = (*RawBuilder)(nil)
	_ RouteBuilder[*rawRoute[*ContinuationContext]] = (*rawRoute[*ContinuationContext])(nil)
)

// newRawRoute binds the builder to its registration.
func newRawRoute[C messageRouteContext](state *commandBuilder) *rawRoute[C] {
	b := &rawRoute[C]{}
	b.routeSettings = bindRouteSettings(state, b)
	return b
}

// Continue registers the callback to run in a separate continuation.
//
//	p.Raw().Continue().Handle(func(c *sdk.ContinuationContext) error { return c.Reply(c.Text()) })
func (b *rawRoute[C]) Continue() *rawRoute[*ContinuationContext] {
	b.state.Continue()
	return newRawRoute[*ContinuationContext](b.state)
}

// Handle registers a manual or automatic reply callback for a matching message.
//
//	p.Raw().Handle(func(c *sdk.MessageContext) error { return c.Reply(c.Text()) })
//
// Run reports a missing, nil, or repeated handler during registration.
func (b *rawRoute[C]) Handle[H matchHandler[C]](handler H) {
	b.handleMatch(handler)
}

// RegexBuilder starts a regular expression route with a [RegexContext] handler.
type RegexBuilder = regexRoute

// regexRoute registers a Go regular expression match.
type regexRoute struct{ matchSettings[*regexRoute] }

var _ RouteBuilder[*RegexBuilder] = (*RegexBuilder)(nil)

// newRegexRoute binds an ordinary regex handler to its registration.
func newRegexRoute(state *commandBuilder) *RegexBuilder {
	b := &regexRoute{}
	b.routeSettings = bindRouteSettings(state, b)
	return b
}

// Continue registers the regex handler to run with a [ContinuationContext].
//
//	p.Regex("^(hi)$").Continue().Handle(func(c *sdk.ContinuationContext, match []string) error {
//		return c.Reply(match[1])
//	})
func (b *regexRoute) Continue() *regexContinuation {
	b.state.Continue()
	next := &regexContinuation{}
	next.routeSettings = bindRouteSettings(b.state, next)
	return next
}

// Handle registers a regex callback that can read captures with [RegexContext.Match].
//
//	p.Regex("^(hi)$").Handle(func(c *sdk.RegexContext) error {
//		return c.Reply(c.Match()[1])
//	})
//
// Run reports a missing, nil, or repeated handler during registration.
func (b *regexRoute) Handle[H matchHandler[*RegexContext]](handler H) {
	b.handleMatch(handler)
}

// regexContinuation registers a regex callback that runs in an independent invocation.
type regexContinuation struct {
	matchSettings[*regexContinuation]
}

var _ RouteBuilder[*regexContinuation] = (*regexContinuation)(nil)

// Handle registers a manual or automatic reply callback with optional match data.
//
//	p.Regex("^(hi)$").Continue().Handle(func(c *sdk.ContinuationContext, match []string) error {
//		return c.Reply(match[1])
//	})
//
// Match index 0 contains the full match. Run rejects missing, nil, or repeated handlers.
func (b *regexContinuation) Handle[H regexContinuationHandler](handler H) {
	b.handleMatch(handler)
}

// Scope shares non-generic registration and configuration on [Plugin] and [SubPlugin].
// Only the SDK can implement its marker method. Use a concrete *Plugin or
// *SubPlugin for helpers that call generic registration methods.
type Scope interface {
	Router
	Every(jobID string, interval time.Duration) *IntervalBuilder
	Cron(jobID, expr string) *CronBuilder
	OnMessage() *MessageBuilder
	BeforeSend() *BeforeSendBuilder
	AfterSend() *AfterSendBuilder
	web.Registrar
	ConfigOptions(name string, fn func(context.Context, options.Query) (options.Page, error))
	Config() config.Config
	pluginScope()
}

// pluginScope seals Scope to SDK plugin registrations.
func (*Plugin) pluginScope() {}

// pluginScope seals Scope to SDK plugin registrations.
func (*SubPlugin) pluginScope() {}
