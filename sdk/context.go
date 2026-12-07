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

// RuleContext exposes the incoming event, session, and match to route predicates.
// Rules should not produce side effects.
type RuleContext struct {
	callContext
	sessionView
	eventView
	incomingText
}

// RPCContext 提供可信直接调用方、继承身份与会话操作，父调用绑定仅在 Handler 内有效。
type RPCContext struct{ conversationContext }

// ToolContext 提供工具回调期间的可信调用方、继承身份和会话操作。
type ToolContext struct{ conversationContext }

// TaskContext 提供调度事件和显式目标操作。
type TaskContext struct{ messageContext }

// SubscriptionContext 提供订阅期间的配置、日志和显式目标操作。
type SubscriptionContext struct{ messageContext }

// PreEventContext exposes a conversation event and propagation control before dispatch.
type PreEventContext struct {
	eventContext
	incomingMessage
}

// BeforeSendContext 提供发送前 Hook 的调用信息与编辑句柄。
type BeforeSendContext struct{ outboundContext }

// AfterSendContext 提供发送后 Hook 的调用信息与编辑句柄。
type AfterSendContext struct{ outboundContext }

// ContinuationContext exposes replies and the event in a continuation, which may wait for another message.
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
	_ context.Context = (*RPCContext)(nil)
	_ context.Context = (*ToolContext)(nil)
	_ context.Context = (*TaskContext)(nil)
	_ context.Context = (*SubscriptionContext)(nil)
	_ context.Context = (*PreEventContext)(nil)
	_ context.Context = (*BeforeSendContext)(nil)
	_ context.Context = (*AfterSendContext)(nil)
	_ context.Context = (*ContinuationContext)(nil)
)

// Context 返回本次调用的取消与期限上下文，保留 Session 和父调用关联。
func (c callContext) Context() context.Context { return c.call.ctx }

// Deadline 返回本次调用的截止时刻。
func (c callContext) Deadline() (time.Time, bool) { return c.Context().Deadline() }

// Done 返回本次调用的取消通知。
func (c callContext) Done() <-chan struct{} { return c.Context().Done() }

// Err 返回本次调用的取消或超期错误。
func (c callContext) Err() error { return c.Context().Err() }

// Value 返回本次调用携带的值。
func (c callContext) Value(key any) any { return c.Context().Value(key) }

// Logger 返回附带本次调用身份的日志入口。
func (c callContext) Logger() *slog.Logger { return c.call.Logger() }

// Config 返回本次调用冻结的完整插件配置。
func (c callContext) Config() config.Values { return c.call.Config() }

// ConfigRevision 返回本次调用冻结的基础配置修订。
func (c callContext) ConfigRevision() uint64 { return c.call.configRevision }

// T 按触发者语言和 Core 默认语言格式化文案。
func (c callContext) T(key string, args ...any) string { return c.call.T(key, args...) }

// SendTo delivers content to sid with the current call's permissions.
//
//	result, err := c.SendTo(session, message.Text("hello"))
//
// Pass at most one options value. Partial delivery can return a receipt and an error.
func (c messageContext) SendTo(sid string, m message.Content, opts ...sendapi.Options) (*message.SendResult, error) {
	options, err := sendOptions(opts)
	if err != nil {
		return nil, err
	}
	return c.call.sendTo(sid, m, options)
}

// Edit updates the message identified by ref and preserves any partial result.
//
//	result, err := c.Edit(ref, message.Text("updated"))
//
// Among the official adapters, only Telegram supports editing.
func (c messageContext) Edit(ref string, m message.Content) (*message.SendResult, error) {
	return c.call.Edit(ref, m)
}

// Delete retracts the referenced messages and preserves per-message results.
//
//	result, err := c.Delete(ref)
//
// Among the official adapters, Telegram and OneBot 11 support deletion.
func (c messageContext) Delete(refs ...string) (*message.DeleteResult, error) {
	return c.call.Delete(refs...)
}

// CallAction executes the platform action for a session or an adapter instance.
//
//	body, err := c.CallAction(session, "example", 1, params)
//
// An empty target uses the current identity according to the declaration's scope.
// Partial results are returned alongside a platform error.
func (c messageContext) CallAction(to, name string, version uint32, params any) (json.RawMessage, error) {
	return c.call.platformAction(to, name, version, params)
}

// Reply sends text and optional segments to the default session using its reply configuration.
//
//	err := c.Reply("received")
//
// A call without a default target returns NO_DEFAULT_TARGET.
func (c conversationContext) Reply(text string, more ...message.Segment) error {
	return c.call.Reply(text, more...)
}

// Send delivers content directly to the default session and preserves any partial result.
//
//	result, err := c.Send(message.Text("hello"), send.Options{ReplyConfig: true})
//
// Pass at most one options value. A call without a default target returns NO_DEFAULT_TARGET.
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

// Stream delivers text increments to the default session using its reply configuration.
//
//	results, err := c.Stream(next)
//
// next returns a text increment and io.EOF to finish. Failures preserve all available receipts.
func (c conversationContext) Stream(next func(context.Context) (string, error)) ([]*message.SendResult, error) {
	return c.call.Stream(next)
}

// GetMessageFormats queries the outbound formats supported by the target session.
//
//	description, err := c.GetMessageFormats(c.Session())
//
// The result includes platform extensions and combination rules. The query uses
// the current call's permissions.
func (c conversationContext) GetMessageFormats(sid string) (*message.OutboundDescription, error) {
	return c.call.getMessageFormats(sid)
}

// Adapter 返回绑定可信平台身份的客户端。
func (c conversationContext) Adapter() (*AdapterClient, error) { return c.call.Adapter() }

// User returns the trusted user ID, or an empty string when the call has no actor.
//
//	user := c.User()
func (c sessionView) User() string { return c.source.User() }

// Session returns the trusted default session, or an empty string when the call has no target.
//
//	session := c.Session()
func (c sessionView) Session() string { return c.source.Session() }

// Instance returns the trusted default adapter instance, or an empty string when the call has no target.
//
//	instance := c.Instance()
func (c sessionView) Instance() string { return c.source.Instance() }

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

// Has checks the trusted actor against the given permission.
//
//	admin := c.Has(permission.Admin)
func (c sessionView) Has(p permissionapi.Permission) bool { return c.source.Has(p) }

// Event returns the event in the current callback view.
//
//	event := c.Event()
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

// Continue schedules fn after the original handler succeeds.
//
//	return c.Continue(replyLater)
//
// A callback outside its original invocation cannot schedule a continuation.
func (c continuableEventContext) Continue(fn func(*ContinuationContext) error) error {
	return c.call.Continue(fn)
}

// Match returns the entire regex match at index 0 followed by its capture groups.
//
//	match := c.Match()
func (c *RegexContext) Match() []string { return c.call.Match() }

// Match returns the entire regex match at index 0 followed by its capture groups.
//
//	groups := c.Match()
//
// For other routes it returns nil.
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

// Caller 返回 Core 下发的直接调用插件 ID；Core 直接调用时为空。
func (c *RPCContext) Caller() string { return c.call.Caller() }

// Caller 返回 Core 下发的直接调用方插件 ID。
func (c *ToolContext) Caller() string { return c.call.Caller() }

// Reentrant 报告可信祖先链是否已包含本工具所属插件。
func (c *ToolContext) Reentrant() bool { return c.call.Reentrant() }

// Event 返回本次任务的调度事件。
func (c *TaskContext) Event() *message.Event { return c.call.Event() }

// Wait waits for the next message from the same user and session.
//
//	next, err := c.Wait(time.Minute)
//
// It returns a view of the new event with the current configuration revision and
// lifetime. A timeout or cancellation returns an error.
func (c *ContinuationContext) Wait(timeout time.Duration) (*ContinuationContext, error) {
	return c.call.Wait(timeout)
}

// EditingRef returns the message reference being edited, or an empty string for a send.
func (c outboundContext) EditingRef() string { return c.call.editingRef() }

// messages 构造共享本次调用状态的消息上下文。
func (c *invocation) messages() messageContext { return messageContext{callContext{c}} }

// conversation adds the trusted session view to message and call operations.
func (c *invocation) conversation() conversationContext {
	return conversationContext{c.messages(), sessionView{c}}
}

// eventView adds the incoming event view to the current conversation.
func (c *invocation) eventView() eventContext {
	return eventContext{c.conversation(), eventView{c}}
}

// commandView 构造命令 Handler 的上下文，保留底层事件和调用状态。
func (c *invocation) commandView() *CommandContext {
	return &CommandContext{c.handlerView()}
}

// continuationView 构造延续 Handler 的上下文，保留底层事件和调用状态。
func (c *invocation) continuationView() *ContinuationContext {
	return &ContinuationContext{c.eventView(), incomingMessage{incomingText{c}}}
}

// routeEventView exposes session tools, propagation, and continuation to the event route.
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
