package sdk

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/AlonaBot/AlonaBot/sdk/config"
	"github.com/AlonaBot/AlonaBot/sdk/message"
	permissionapi "github.com/AlonaBot/AlonaBot/sdk/permission"
	sendapi "github.com/AlonaBot/AlonaBot/sdk/send"
)

// callContext provides the lifetime and configuration shared by the callback views.
type callContext struct{ call *invocation }

// sessionView shares the trusted identity and permission accessors.
type sessionView struct{ source *invocation }

// eventView exposes the incoming event and its text.
type eventView struct{ source *invocation }

type messageContext struct{ callContext }

type conversationContext struct {
	messageContext
	sessionView
}

type eventContext struct {
	conversationContext
	eventView
}

type handlerContext struct{ eventContext }

type outboundContext struct {
	callContext
	sessionView
}

// CommandContext exposes the incoming path command, replies, and continuation registration.
type CommandContext struct{ handlerContext }

// MessageContext exposes the message, replies, and continuation registration for a text or raw match.
type MessageContext struct{ handlerContext }

// RegexContext exposes message operations and the captures from a regex match.
type RegexContext struct{ handlerContext }

// EventContext exposes a platform event or button click, replies, and propagation and continuation registration.
type EventContext struct{ handlerContext }

// RuleContext exposes the incoming event, session, and match to route predicates.
// Rules should not produce side effects.
type RuleContext struct {
	callContext
	sessionView
	eventView
}

// RPCContext 提供可信直接调用方、继承身份与会话操作，父调用绑定仅在 Handler 内有效。
type RPCContext struct{ conversationContext }

// ToolContext 提供工具回调期间的可信调用方、继承身份和会话操作。
type ToolContext struct{ conversationContext }

// TaskContext 提供调度事件和显式目标操作。
type TaskContext struct{ messageContext }

// SubscriptionContext 提供订阅期间的配置、日志和显式目标操作。
type SubscriptionContext struct{ messageContext }

// PreEventContext 提供入站事件信息和传播控制，载荷通过返回值改写。
type PreEventContext struct{ eventContext }

// BeforeSendContext 提供发送前 Hook 的调用信息与编辑句柄。
type BeforeSendContext struct{ outboundContext }

// AfterSendContext 提供发送后 Hook 的调用信息与编辑句柄。
type AfterSendContext struct{ outboundContext }

// ContinuationContext 提供延续期间的事件、回复和下一条消息等待。
type ContinuationContext struct{ eventContext }

var (
	_ context.Context = (*CommandContext)(nil)
	_ context.Context = (*MessageContext)(nil)
	_ context.Context = (*RegexContext)(nil)
	_ context.Context = (*EventContext)(nil)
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

// SendTo 向显式会话发送，保留父调用与部分结果。
func (c messageContext) SendTo(sid string, m message.Content, opts ...sendapi.Option) (*message.SendResult, error) {
	return c.call.SendTo(sid, m, opts...)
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

// CallAction executes a platform action on the specified session and retains partial results.
//
//	body, err := c.CallAction(session, "example", 1, params, send.Via("bot"))
//
// Pass an empty session for an account action.
func (c messageContext) CallAction(to, name string, version uint32, params any, opts ...sendapi.TargetOption) (json.RawMessage, error) {
	return c.call.platformAction(to, name, version, params, false, opts...)
}

// Reply 将文本与片段回复到默认会话；缺少目标时返回 NO_DEFAULT_TARGET。
func (c conversationContext) Reply(text string, more ...message.Segment) error {
	return c.call.Reply(text, more...)
}

// Send 向默认会话发送，保留已确认的部分结果。
func (c conversationContext) Send(m message.Content, opts ...sendapi.Option) (*message.SendResult, error) {
	return c.call.Send(m, opts...)
}

// Stream 向可信默认会话增量发送文本，按平台能力决定编辑方式与单条文本上限。
// next 返回的文本先处理，io.EOF 正常结束；失败时按请求顺序保留全部已有回执。
func (c conversationContext) Stream(next func(context.Context) (string, error)) ([]*message.SendResult, error) {
	return c.call.Stream(next)
}

// ReadNodes reads the forward nodes in the default session and preserves any partial result.
//
//	nodes, err := c.ReadNodes(forward)
//
// Among the official adapters, only OneBot 11 supports this query.
func (c conversationContext) ReadNodes(segment message.ForwardSegment) ([]message.ForwardItem, error) {
	return c.call.ReadNodes(segment)
}

// DescribeMessage reads the target's outbound formats using the current call's permissions.
//
//	description, err := c.DescribeMessage(session, send.Via("bot"))
func (c conversationContext) DescribeMessage(to string, opts ...sendapi.TargetOption) (*message.OutboundDescription, error) {
	return c.call.DescribeMessage(to, opts...)
}

// CheckMessage checks a message using the current call's permissions and returns its support status.
//
//	status, err := c.CheckMessage(session, message.Text("hello"), send.Via("bot"))
func (c conversationContext) CheckMessage(to string, content message.Content, opts ...sendapi.TargetOption) (message.SupportStatus, error) {
	return c.call.CheckMessage(to, content, opts...)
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
func (c eventView) Text() string { return c.source.Text() }

// CommandConsumed reports whether the command stage consumed the event.
//
//	consumed := c.CommandConsumed()
func (c EventContext) CommandConsumed() bool { return c.call.CommandConsumed() }

// CommandConsumed reports whether the command stage consumed the event seen by the rule.
//
//	consumed := c.CommandConsumed()
func (c RuleContext) CommandConsumed() bool { return c.call.CommandConsumed() }

// CommandConsumed reports whether the original event was consumed by the command stage.
//
//	consumed := c.CommandConsumed()
//
// Wait returns a new event before its command stage.
func (c ContinuationContext) CommandConsumed() bool { return c.call.CommandConsumed() }

// CommandConsumed reports the consumption flag while the pre-event hook is running.
//
//	consumed := c.CommandConsumed()
func (c PreEventContext) CommandConsumed() bool { return c.call.CommandConsumed() }

// StopPropagation 锁存当前原始 Handler 的停止传播标记。
func (c handlerContext) StopPropagation() { c.call.StopPropagation() }

// Continue 登记原始 Handler 成功结束后执行的延续函数。
func (c handlerContext) Continue(fn func(*ContinuationContext) error) error {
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

// StopPropagation 终止当前入站事件的后续分发。
func (c *PreEventContext) StopPropagation() { c.call.StopPropagation() }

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

// Editing 返回本次出站 Hook 的编辑句柄，发送操作返回空串。
func (c outboundContext) Editing() string { return c.call.Editing() }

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
	return &CommandContext{handlerContext{c.eventView()}}
}

// continuationView 构造延续 Handler 的上下文，保留底层事件和调用状态。
func (c *invocation) continuationView() *ContinuationContext {
	return &ContinuationContext{c.eventView()}
}

// eventHandlerView 按调用是否为延续构造 ContinuationContext 或 EventContext。
func (c *invocation) eventHandlerView() any {
	if c.continuation {
		return c.continuationView()
	}
	return &EventContext{handlerContext{c.eventView()}}
}
