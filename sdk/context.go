package sdk

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/AlonaBot/AlonaBot/sdk/config"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
	"github.com/AlonaBot/AlonaBot/sdk/message"
	permissionapi "github.com/AlonaBot/AlonaBot/sdk/permission"
	sendapi "github.com/AlonaBot/AlonaBot/sdk/send"
)

// callContext provides the lifetime and configuration shared by the callback views.
type callContext struct{ call *invocation }

// sessionView shares the trusted identity and permission accessors.
type sessionView struct{ source *invocation }

// eventView exposes the incoming event.
type eventView struct{ source *invocation }

// incomingText exposes text to callbacks that process messages.
type incomingText struct{ source *invocation }

// incomingMessage adds message reads to contexts that can access the incoming event.
type incomingMessage struct{ incomingText }

type messageContext struct{ callContext }

type conversationContext struct {
	messageContext
	sessionView
}

type eventContext struct {
	conversationContext
	eventView
}

type continuableEventContext struct{ eventContext }

type routeEventContext struct{ continuableEventContext }

type handlerContext struct {
	routeEventContext
	incomingMessage
}

type outboundContext struct {
	callContext
	sessionView
}

// CommandContext exposes the incoming path command, replies, and continuation registration.
//
// See [Context by callback].
//
// [Context by callback]: https://alonabot.github.io/en/docs/tutorial/messages#context-by-callback
type CommandContext struct{ handlerContext }

// MessageContext exposes message text, replies, and continuation registration.
type MessageContext struct{ handlerContext }

// RegexContext exposes message operations and the captures from a regex match.
type RegexContext struct{ handlerContext }

// EventContext exposes a conversation event, replies, and propagation and continuation registration.
type EventContext struct{ routeEventContext }

// ButtonContext exposes the signed click, replies, and continuation registration.
type ButtonContext struct{ continuableEventContext }

type accountContext struct {
	messageContext
	eventView
}

// AccountContext exposes an account event and operations with explicit targets.
type AccountContext struct{ accountContext }

// AccountPreEventContext exposes the account event and lets a hook stop dispatch.
type AccountPreEventContext struct{ accountContext }

// RuleContext exposes the incoming event, chat and match to route predicates.
// Rules should not produce side effects.
type RuleContext struct {
	callContext
	sessionView
	eventView
	incomingText
}

// serviceView shares caller and session identity across service callbacks.
type serviceView struct {
	callContext
	sessionView
}

// RPCContext exposes caller identity, inherited chat identity and reentry status
// to unary and streaming RPC handlers. Return results to the caller for delivery.
// The handler's binding as a parent call ends when it returns.
type RPCContext struct{ serviceView }

// AgentHookContext exposes the caller and inherited chat identity to Agent
// hooks, goal checkers and observers.
type AgentHookContext struct{ serviceView }

// AvailabilityContext exposes caller and session identity when Core lists
// commands and rechecks availability before dispatch. Checks should be read-only.
type AvailabilityContext struct{ serviceView }

// VisibilityContext exposes the current caller and session identity when Core
// lists tools to decide whether the model should see a full definition up front.
// Checks should be read-only.
type VisibilityContext struct{ serviceView }

// ToolContext exposes caller identity and any inherited chat during a tool callback.
type ToolContext struct{ conversationContext }

// TaskContext exposes the scheduled event and message operations that take explicit targets.
type TaskContext struct{ messageContext }

// SubscriptionContext exposes config, logging and explicit-target operations for a subscription callback.
type SubscriptionContext struct{ messageContext }

// PreEventContext exposes a conversation event and propagation control before dispatch.
type PreEventContext struct {
	eventContext
	incomingMessage
}

// BeforeSendContext exposes the outbound call's identity and any message reference being edited.
type BeforeSendContext struct{ outboundContext }

// AfterSendContext exposes the completed outbound call's identity and any message reference edited.
type AfterSendContext struct{ outboundContext }

// ContinuationContext exposes replies and the event in a continuation, which may wait for another message.
// A continuation started by [RPCContext.Continue] has no event, so Event returns nil.
type ContinuationContext struct {
	eventContext
	incomingMessage
}

var (
	_ context.Context = (*CommandContext)(nil)
	_ context.Context = (*MessageContext)(nil)
	_ context.Context = (*RegexContext)(nil)
	_ context.Context = (*EventContext)(nil)
	_ context.Context = (*ButtonContext)(nil)
	_ context.Context = (*AccountContext)(nil)
	_ context.Context = (*AccountPreEventContext)(nil)
	_ context.Context = (*RuleContext)(nil)
	_ context.Context = (*AvailabilityContext)(nil)
	_ context.Context = (*VisibilityContext)(nil)
	_ context.Context = (*RPCContext)(nil)
	_ context.Context = (*AgentHookContext)(nil)
	_ context.Context = (*ToolContext)(nil)
	_ context.Context = (*TaskContext)(nil)
	_ context.Context = (*SubscriptionContext)(nil)
	_ context.Context = (*PreEventContext)(nil)
	_ context.Context = (*BeforeSendContext)(nil)
	_ context.Context = (*AfterSendContext)(nil)
	_ context.Context = (*ContinuationContext)(nil)
)

// Context returns the call's context, including its component and parent call.
func (c callContext) Context() context.Context { return c.call.ctx }

// Deadline returns the call's deadline and whether one is set.
func (c callContext) Deadline() (time.Time, bool) { return c.Context().Deadline() }

// Done returns the channel closed when the call's context ends.
func (c callContext) Done() <-chan struct{} { return c.Context().Done() }

// Err reports why the call's context ended, or returns nil while it is active.
func (c callContext) Err() error { return c.Context().Err() }

// Value returns the value associated with key in the call's context.
func (c callContext) Value(key any) any { return c.Context().Value(key) }

// Logger returns the component logger with this call's trace, route and call ID.
//
// See [Logging].
//
// [Logging]: https://alonabot.github.io/en/docs/tutorial/messages#logging
func (c callContext) Logger() *slog.Logger { return c.call.Logger() }

// Config returns the plugin configuration snapshot for this call.
//
// Read a declared setting, including profile overrides when Core selects a profile.
//
//	limit := c.Config().Int("limit")
//
// Read a field from an object declared in the schema.
//
//	server := c.Config().Object("server")
//	endpoint := server.String("endpoint")
//
// The view includes any overrides for the profile Core selected. See [Read values].
//
// [Read values]: https://alonabot.github.io/en/docs/tutorial/config#read-values
func (c callContext) Config() config.Config { return c.call.Config() }

// T formats a message from the plugin's translation catalog.
//
//	text := c.T("welcome", "user", displayName)
//
// Pass alternating argument names and values. T selects a locale using the
// actor's locale first and Core's default locale second. A missing translation
// uses the en-US source text. An unknown key is returned as text.
//
// See [Language files and placeholders].
//
// [Language files and placeholders]: https://alonabot.github.io/en/docs/advanced/i18n#language-files-and-placeholders
func (c callContext) T(key string, args ...any) string { return c.call.T(key, args...) }

// SendTo delivers content to the chat identified by sid using the current call's permissions.
//
// Send a scheduled report to an explicit chat.
//
//	_, err := c.SendTo("mybot:group:42", message.Text("The daily report is ready."))
//	return err
//
// Build the target SID when your report belongs in a specific topic.
//
//	target := message.SID(instanceID, message.ChatGroup, chatID, topicID)
//	receipt, err := c.SendTo(target, message.Text("An export completed."))
//	if err != nil {
//		return err
//	}
//	c.Logger().Info("report delivered", "refs", receipt.Refs())
//
// sid must be a chat SID, such as "mybot:group:42". Pass at most one options
// value. An invalid SID or excess options returns [errcode.InvalidArgument].
// Partial delivery can return a receipt and an error.
//
// See [Send to another session].
//
// [Send to another session]: https://alonabot.github.io/en/docs/advanced/media#send-to-another-session
func (c messageContext) SendTo(sid string, m message.Content, opts ...sendapi.Options) (*message.SendResult, error) {
	options, err := sendOptions(opts)
	if err != nil {
		return nil, err
	}
	return c.call.sendTo(sid, m, options)
}

// Edit updates the message identified by ref and preserves any partial result.
//
// Replace a message after a status changes.
//
//	_, err := c.Edit(statusRef, message.Text("Export complete."))
//	return err
//
// In a conversation handler, send a new status message if the adapter does not support edits.
//
//	_, err := c.Edit(statusRef, message.Text("Export complete."))
//	if errcode.Of(err) == errcode.Unsupported {
//		_, err = c.Send(message.Text("Export complete."))
//	}
//	return err
//
// Pass the message reference from a send receipt and the replacement content.
// Core returns [errcode.Unsupported] if the target adapter does not support edits.
//
// See [Edit and delete].
//
// [Edit and delete]: https://alonabot.github.io/en/docs/advanced/media#edit-and-delete
func (c messageContext) Edit(ref string, m message.Content) (*message.SendResult, error) {
	return c.call.Edit(ref, m)
}

// Delete retracts the referenced messages and preserves per-message results.
//
//	result, err := c.Delete(ref)
//
// Pass 1 to 100 message references from the same chat and instance. Invalid
// references fail with [errcode.InvalidArgument]. An adapter error can
// accompany a receipt containing the results for individual messages.
//
// See [Edit and delete].
//
// [Edit and delete]: https://alonabot.github.io/en/docs/advanced/media#edit-and-delete
func (c messageContext) Delete(refs ...string) (*message.DeleteResult, error) {
	return c.call.Delete(refs...)
}

// CallAction executes a platform action for a chat or adapter account.
//
// Call the adapter's declared chat action with an explicit chat target.
//
//	body, err := c.CallAction("mybot:group:42", "example.rename_chat", 1, map[string]string{"title": "Support"})
//	if err != nil {
//		return err
//	}
//	c.Logger().Debug("rename result", "bytes", len(body))
//
// Call the adapter's declared account action on the current handler's account.
//
//	body, err := c.CallAction("", "example.account_status", 1, struct{}{})
//	if err != nil {
//		return err
//	}
//	c.Logger().Debug("account status result", "bytes", len(body))
//
// See [AdapterClient.CallAction] for how to choose a target, qualify the name,
// and handle a result returned alongside a platform error.
func (c messageContext) CallAction(to, name string, version uint32, params any) (json.RawMessage, error) {
	return c.call.platformAction(to, name, version, params)
}

// Reply sends text and optional segments to the default chat using its reply settings.
//
// Use the chat's reply settings for a plain text acknowledgment.
//
//	return c.Reply("Received.")
//
// Add a mention alongside the reply text.
//
//	return c.Reply("Thanks for the report, ", message.Mention(reporterID))
//
// The reply settings in Core can add a mention, quote or prefix. A call without
// a default target returns [errcode.NoDefaultTarget].
//
// See [Reply to a message].
//
// [Reply to a message]: https://alonabot.github.io/en/docs/tutorial/messages#reply
func (c conversationContext) Reply(text string, more ...message.Segment) error {
	return c.call.Reply(text, more...)
}

// Send delivers content to the default chat and returns any available receipt.
//
// Keep the receipt so you can refer to the new message later.
//
//	receipt, err := c.Send(message.Text("Export started."))
//	if err != nil {
//		return err
//	}
//	ref := receipt.Ref()
//
// Quote the incoming message without applying the rest of the chat's reply settings.
//
//	_, err := c.Send(message.Text("Your export is ready."), send.Options{Quote: true})
//	return err
//
// Pass at most one options value. By default Send sends the given content
// without applying reply settings. A missing default target returns
// [errcode.NoDefaultTarget].
//
// See [Send images and files].
//
// [Send images and files]: https://alonabot.github.io/en/docs/advanced/media#send-images-and-files
func (c conversationContext) Send(m message.Content, opts ...sendapi.Options) (*message.SendResult, error) {
	options, err := sendOptions(opts)
	if err != nil {
		return nil, err
	}
	return c.call.send(m, options)
}

// sendOptions accepts one options value or returns the direct-send defaults.
func sendOptions(opts []sendapi.Options) (registry.SendOptions, error) {
	switch len(opts) {
	case 0:
		return registry.SendOptions{}, nil
	case 1:
		return registry.SendOptions(opts[0]), nil
	default:
		return registry.SendOptions{}, errcode.InvalidArgument.New("send accepts at most one options value")
	}
}

// Stream sends incremental text to the default chat using its reply settings.
//
// Pass your generator's next-text function to stream a live reply.
//
//	_, err := c.Stream(nextText)
//	return err
//
// Stream lines from an in-memory report, including a final line without a newline.
//
//	reader := bufio.NewReader(strings.NewReader(report))
//	_, err := c.Stream(func(ctx context.Context) (string, error) {
//		if err := ctx.Err(); err != nil {
//			return "", err
//		}
//		return reader.ReadString('\n')
//	})
//	return err
//
// next returns a text increment and can return [io.EOF] with its final text.
// Stream returns one [message.StreamMessage] per platform message in send order,
// including entries produced before an error. Only a [message.SendAccepted]
// receipt advances Accepted; a final [message.SendUnknown] receipt keeps the
// previous prefix and sets Unknown. For a chat without edit support, Stream
// buffers the text until EOF. On cancellation or a buffered input error,
// generated text is split at the same limits. Unsent entries have only Text.
// Pass a non-nil callback and use its context to
// stop reading when the call is canceled.
//
// See [Streaming replies].
//
// [Streaming replies]: https://alonabot.github.io/en/docs/advanced/media#streaming
func (c conversationContext) Stream(next func(context.Context) (string, error)) ([]message.StreamMessage, error) {
	return c.call.Stream(next)
}

// GetMessageFormats queries the formats the target chat can receive.
//
//	description, err := c.GetMessageFormats(c.Session())
//
// Pass a chat SID. The result includes platform extensions and combination
// rules. The query uses the current call's permissions and returns
// [errcode.InvalidArgument] for an invalid SID.
func (c conversationContext) GetMessageFormats(sid string) (*message.OutboundDescription, error) {
	return c.call.getMessageFormats(sid)
}

// Adapter returns a client bound to the handler's trusted platform identity.
//
//	client, err := c.Adapter()
//
// Use the client within this callback. An absent adapter, instance or account
// ID returns [errcode.NoDefaultTarget]. An expired handler returns
// [errcode.FailedPrecondition].
func (c conversationContext) Adapter() (*AdapterClient, error) { return c.call.Adapter() }

// User returns the trusted user ID, or an empty string when the call has no actor.
//
//	user := c.User()
func (c sessionView) User() string { return c.source.User() }

// Session returns the trusted default chat's SID, or an empty string when there is no chat.
//
//	session := c.Session()
func (c sessionView) Session() string { return c.source.Session() }

// Instance returns the trusted default adapter instance, or an empty string when the call has no target.
//
//	instance := c.Instance()
func (c sessionView) Instance() string { return c.source.Instance() }

// AdapterID returns the platform ID of the trusted default adapter, or an empty string when the call has no target.
// Use [CommandContext.Adapter] or [EventContext.Adapter] for platform actions.
//
//	platform := c.AdapterID()
func (c sessionView) AdapterID() string { return c.source.AdapterID() }

// ChatType returns the trusted chat type, or message.ChatUnspecified when it is absent.
//
//	isChannel := c.ChatType() == message.ChatChannel
func (c sessionView) ChatType() message.ChatType { return c.source.ChatType() }

// IsPrivate reports whether the trusted chat type is private.
//
//	private := c.IsPrivate()
func (c sessionView) IsPrivate() bool { return c.source.IsPrivate() }

// IsGroup reports whether the trusted chat type is group.
//
//	group := c.IsGroup()
func (c sessionView) IsGroup() bool { return c.source.IsGroup() }

// Has reports whether the trusted actor has any permission in p.
//
// Use an actor permission to control which help text to show.
//
//	showAdminHelp := c.Has(permission.Admin)
//
// Require either Core or chat administrator permission before proceeding.
//
//	if !c.Has(permission.Admin.Or(permission.ChatAdmin)) {
//		return errcode.PermissionDenied.New("administrator permission required")
//	}
//	return clearReports(c)
//
// An empty requirement, such as permission.Anyone, passes even when
// there is no actor.
//
// See [Check within a handler].
//
// [Check within a handler]: https://alonabot.github.io/en/docs/advanced/permissions#check-within-a-handler
func (c sessionView) Has(p permissionapi.Permission) bool { return c.source.Has(p) }

// Event returns the event shared by the current invocation's callback views.
// Treat it as read-only. Copy any fields or payload data you need to change.
func (c eventView) Event() *message.Event { return c.source.Event() }

// Text returns the text of a message.created event and an empty string for other events.
//
//	text := c.Text()
func (c incomingText) Text() string { return c.source.Text() }

// CommandConsumed reports whether the command stage consumed the event seen by the rule.
//
//	consumed := c.CommandConsumed()
func (c RuleContext) CommandConsumed() bool { return c.call.CommandConsumed() }

// StopPropagation stops further dispatch after the original handler returns.
//
//	c.StopPropagation()
func (c routeEventContext) StopPropagation() { c.call.StopPropagation() }

// Continue requests a separate callback after this handler returns successfully.
//
// Acknowledge the original message and then start an independent follow-up.
//
//	if err := c.Reply("Checking availability."); err != nil {
//		return err
//	}
//	return c.Continue(func(next *sdk.ContinuationContext) error {
//		return checkAvailability(next)
//	})
//
// Keep a reference to the original message for your follow-up.
//
//	requestRef := c.Event().Ref()
//	return c.Continue(func(next *sdk.ContinuationContext) error {
//		return processRequest(next, requestRef)
//	})
//
// Call Continue at most once from an active original handler with a trusted
// actor and default chat. Otherwise it returns [errcode.FailedPrecondition].
// A nil callback returns [errcode.InvalidArgument]. See [Starting a continuation].
//
// [Starting a continuation]: https://alonabot.github.io/en/docs/tutorial/conversation#continue-from-inside-a-handler
func (c continuableEventContext) Continue(fn func(*ContinuationContext) error) error {
	return c.call.Continue(fn)
}

// Match returns the entire regex match at index 0 followed by its capture groups.
//
//	match := c.Match()
//
// The slice shares storage with the current invocation. Copy it before editing.
func (c *RegexContext) Match() []string { return c.call.Match() }

// Match returns the entire regex match at index 0 followed by its capture groups.
//
//	groups := c.Match()
//
// For other routes it returns nil. The slice shares storage with the current
// invocation. Copy it before editing.
func (c *RuleContext) Match() []string { return c.call.Match() }

// StopPropagation stops dispatch of the current incoming event.
//
//	c.StopPropagation()
func (c *PreEventContext) StopPropagation() { c.call.StopPropagation() }

// StopPropagation stops dispatch of the current account event.
//
//	c.StopPropagation()
func (c *AccountPreEventContext) StopPropagation() { c.call.StopPropagation() }

// Instance returns the trusted adapter instance ID for this account event.
//
//	instance := c.Instance()
func (c accountContext) Instance() string { return c.call.event.GetAdapterInstanceId() }

// Caller returns the direct caller's plugin ID, or an empty string for a direct Core call.
//
//	caller := c.Caller()
func (c serviceView) Caller() string { return c.call.Caller() }

// Caller returns the direct caller's plugin ID supplied by Core.
func (c *ToolContext) Caller() string { return c.call.Caller() }

// Reentrant reports whether the call ancestry already includes this tool's plugin.
func (c *ToolContext) Reentrant() bool { return c.call.Reentrant() }

// Event returns the scheduling event shared by this invocation.
// Copy any fields or payload data you need to change.
func (c *TaskContext) Event() *message.Event { return c.call.Event() }

// Wait receives the next message from the same actor in the same chat.
//
// Include the next incoming message's text in the confirmation.
//
//	answer, err := c.Wait(time.Minute)
//	if err != nil {
//		return err
//	}
//	return answer.Reply("Saved: " + answer.Text())
//
// Tell the user when the answer window expires and propagate other failures.
//
//	answer, err := c.Wait(time.Minute)
//	if errcode.Of(err) == errcode.DeadlineExceeded {
//		return c.Reply("This prompt expired. Run the command again.")
//	}
//	if err != nil {
//		return err
//	}
//	return answer.Reply("Thanks for confirming.")
//
// Wait requires an active continuation and returns [errcode.FailedPrecondition]
// otherwise. It rounds timeout down to whole milliseconds. The rounded value
// must be at least 1 and at most the smaller of Core's configured limit and
// 4,294,967,295 milliseconds. An out-of-range value returns [errcode.InvalidArgument].
//
// The returned context represents the new event and keeps the continuation's
// lifetime and config snapshot. If Core adds an automatic quote to a reply,
// it quotes the message that started the continuation.
//
// If the wait expires, Core returns [errcode.DeadlineExceeded].
// An existing waiter for the same actor and chat returns [errcode.AlreadyExists].
// Canceling the continuation also ends the wait.
//
// See [Waiting for the next message].
//
// [Waiting for the next message]: https://alonabot.github.io/en/docs/tutorial/conversation#wait-for-the-next-message
func (c *ContinuationContext) Wait(timeout time.Duration) (*ContinuationContext, error) {
	return c.call.Wait(timeout)
}

// EditingRef returns the message reference being edited, or an empty string for a send.
func (c outboundContext) EditingRef() string { return c.call.editingRef() }

// messages builds a message context that shares this invocation's state.
func (c *invocation) messages() messageContext { return messageContext{callContext{c}} }

// conversation adds the trusted chat view to message and call operations.
func (c *invocation) conversation() conversationContext {
	return conversationContext{c.messages(), sessionView{c}}
}

// eventView adds the incoming event view to the current conversation.
func (c *invocation) eventView() eventContext {
	return eventContext{c.conversation(), eventView{c}}
}

// commandView exposes command operations on the shared invocation.
func (c *invocation) commandView() *CommandContext {
	return &CommandContext{c.handlerView()}
}

// continuationView exposes the event and message text to a continuation.
func (c *invocation) continuationView() *ContinuationContext {
	return &ContinuationContext{c.eventView(), incomingMessage{incomingText{c}}}
}

// routeEventView exposes chat operations, propagation and continuation to the event route.
func (c *invocation) routeEventView() routeEventContext {
	return routeEventContext{continuableEventContext{c.eventView()}}
}

// handlerView adds text to a command or message callback.
func (c *invocation) handlerView() handlerContext {
	return handlerContext{c.routeEventView(), incomingMessage{incomingText{c}}}
}

// accountView exposes the event and explicit operations without a conversation.
func (c *invocation) accountView() accountContext {
	return accountContext{c.messages(), eventView{c}}
}
