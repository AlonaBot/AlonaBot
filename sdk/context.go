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

// callContext 共享调用有效期和配置；公开视图不嵌入完整 invocation。
type callContext struct{ call *invocation }
type messageContext struct{ callContext }
type conversationContext struct{ messageContext }
type eventContext struct{ conversationContext }
type handlerContext struct{ eventContext }
type outboundContext struct{ callContext }

// CommandContext 提供命令与文本匹配的回复、捕获组和延续操作。
type CommandContext struct{ handlerContext }

// EventContext 提供平台事件与按钮的回复、传播和延续操作。
type EventContext struct{ handlerContext }

// RuleContext 提供条件判断期间的事件、匹配和传播操作。
type RuleContext struct{ eventContext }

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

// Edit 编辑消息句柄指定的消息。
func (c messageContext) Edit(ref string, m message.Content) (*message.SendResult, error) {
	return c.call.Edit(ref, m)
}

// Delete 撤回消息句柄指定的消息。
func (c messageContext) Delete(refs ...string) (*message.DeleteResult, error) {
	return c.call.Delete(refs...)
}

// CallAction 对显式目标执行平台动作，账号动作传空会话。
func (c messageContext) CallAction(to, name string, version uint32, params any, opts ...sendapi.Option) (json.RawMessage, error) {
	return c.call.CallAction(to, name, version, params, opts...)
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

// ReadNodes 沿可信父调用查询默认会话中的转发节点。
func (c conversationContext) ReadNodes(segment message.ForwardSegment) ([]message.ForwardItem, error) {
	return c.call.ReadNodes(segment)
}

// DescribeMessage 沿可信父调用查询目标实例的出站描述。
func (c conversationContext) DescribeMessage(to string, opts ...sendapi.Option) (*message.OutboundDescription, error) {
	return c.call.DescribeMessage(to, opts...)
}

// CheckMessage 沿可信父调用只读预检消息，保留原会话回复许可。
func (c conversationContext) CheckMessage(to string, content message.Content, opts ...sendapi.Option) (message.SupportStatus, error) {
	return c.call.CheckMessage(to, content, opts...)
}

// Adapter 返回绑定可信平台身份的客户端。
func (c conversationContext) Adapter() (*AdapterClient, error) { return c.call.Adapter() }

// User 返回可信触发者，没有 Actor 时为空。
func (c conversationContext) User() string { return c.call.User() }

// Session 返回默认会话，没有目标时为空。
func (c conversationContext) Session() string { return c.call.Session() }

// Instance 返回默认平台实例，没有目标时为空。
func (c conversationContext) Instance() string { return c.call.Instance() }

// ChatType 返回可信会话类型，缺省为 ChatUnspecified。
func (c conversationContext) ChatType() message.ChatType { return c.call.ChatType() }

// IsPrivate 报告本次调用是否来自私聊。
func (c conversationContext) IsPrivate() bool { return c.call.IsPrivate() }

// IsGroup 报告本次调用是否来自群聊。
func (c conversationContext) IsGroup() bool { return c.call.IsGroup() }

// IsChannel 报告本次调用是否来自频道。
func (c conversationContext) IsChannel() bool { return c.call.IsChannel() }

// Has 检查触发者是否具有指定权限。
func (c conversationContext) Has(p permissionapi.Permission) bool { return c.call.Has(p) }

// Event 返回当前平台事件。
func (c eventContext) Event() *message.Event { return c.call.Event() }

// Text 返回 message.created 的纯文本，其他事件为空。
func (c eventContext) Text() string { return c.call.Text() }

// CommandConsumed 返回本条消息的命令消费结果。
func (c eventContext) CommandConsumed() bool { return c.call.CommandConsumed() }

// StopPropagation 锁存当前原始 Handler 的停止传播标记。
func (c handlerContext) StopPropagation() { c.call.StopPropagation() }

// Continue 登记原始 Handler 成功结束后执行的延续函数。
func (c handlerContext) Continue(fn func(*ContinuationContext) error) error {
	return c.call.Continue(fn)
}

// Match 返回 Regex 捕获组，其他匹配方式返回 nil。
func (c *CommandContext) Match() []string { return c.call.Match() }

// Match 返回当前命令的 Regex 捕获组，事件条件返回 nil。
func (c *RuleContext) Match() []string { return c.call.Match() }

// StopPropagation 锁存条件判断期间的停止传播标记。
func (c *RuleContext) StopPropagation() { c.call.StopPropagation() }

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

// Wait 等待原会话中同用户的下一条消息，返回视图与当前延续共同失效。
func (c *ContinuationContext) Wait(timeout time.Duration) (*ContinuationContext, error) {
	return c.call.Wait(timeout)
}

// Editing 返回本次出站 Hook 的编辑句柄，发送操作返回空串。
func (c outboundContext) Editing() string { return c.call.Editing() }

// User 返回继承的可信触发者，没有 Actor 时为空。
func (c outboundContext) User() string { return c.call.User() }

// Session 返回继承的默认会话，没有目标时为空。
func (c outboundContext) Session() string { return c.call.Session() }

// Instance 返回继承的默认实例，没有目标时为空。
func (c outboundContext) Instance() string { return c.call.Instance() }

// ChatType 返回继承的可信会话类型。
func (c outboundContext) ChatType() message.ChatType { return c.call.ChatType() }

// IsPrivate 报告原调用是否来自私聊。
func (c outboundContext) IsPrivate() bool { return c.call.IsPrivate() }

// IsGroup 报告原调用是否来自群聊。
func (c outboundContext) IsGroup() bool { return c.call.IsGroup() }

// IsChannel 报告原调用是否来自频道。
func (c outboundContext) IsChannel() bool { return c.call.IsChannel() }

// Has 检查继承触发者的权限。
func (c outboundContext) Has(p permissionapi.Permission) bool { return c.call.Has(p) }

// messages 构造共享本次调用状态的消息上下文。
func (c *invocation) messages() messageContext { return messageContext{callContext{c}} }

// conversation 构造共享本次调用状态并可读取会话的上下文。
func (c *invocation) conversation() conversationContext { return conversationContext{c.messages()} }

// eventView 构造共享本次调用状态并可读取事件的上下文。
func (c *invocation) eventView() eventContext { return eventContext{c.conversation()} }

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
