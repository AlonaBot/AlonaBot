# 按回调选择 Context

本页说明各类回调的 Context 类型、专属操作、默认目标与回复配置，面向编写回调的组件作者。
更新时机：新增或改变回调 Context、默认目标或回复配置规则时。

命令里直接使用 `c.Reply`；回调参数类型决定补全中显示的操作。各类型都实现 `context.Context`，可直接传给分类客户端，共享配置、翻译、日志和调用有效期。

根 SDK 登记与分派 RPC，`sdk/rpc` 声明与调用服务；RPC Handler 返回即撤销父调用绑定。

| 回调 | Context | 专属操作或信息 |
| --- | --- | --- |
| 路径命令 | `CommandContext` | 命令参数、回复、停止传播、发起延续 |
| 文本匹配、Raw、新消息订阅 | `MessageContext` | 消息、回复、停止传播、发起延续 |
| 正则 | `RegexContext` | `Match`、回复、停止传播、发起延续 |
| 会话事件 | `EventContext` | 事件、回复、停止传播、发起延续 |
| 签发的按钮点击 | `ButtonContext` | 点击、回复、发起延续 |
| 账号事件 | `AccountContext` | 账号实例、事件、显式目标发送与动作 |
| 条件判断 | `RuleContext` | 只读事件、匹配、权限和命令消费信息 |
| 命令可用性判断（`AvailableWhen`） | `AvailabilityContext` | 调用方、用户、会话、平台 ID 和权限，只读判断 |
| 工具常驻可见判断（`Visible`） | `VisibilityContext` | 调用方、用户、会话、平台 ID 和权限，只读判断，禁止递归调用 `tool.List` |
| 普通 RPC、流式 RPC | `RPCContext` | `Caller`、继承的用户、会话与平台 ID、权限、`Reentrant` |
| Agent 钩子、目标检查器与观察者 | `AgentHookContext` | `Caller`、继承的用户、会话与平台 ID、权限 |
| 静态与动态任务 | `TaskContext` | 调度事件、显式目标发送与动作 |
| 发布订阅 | `SubscriptionContext` | 显式目标发送与动作 |
| 会话入站 Hook | `PreEventContext` | 事件、传播控制。可改写的事件通过返回值替换载荷 |
| 账号入站 Hook | `AccountPreEventContext` | 账号实例、显式目标操作、传播控制和载荷改写 |
| 出站 Hook | `BeforeSendContext`、`AfterSendContext` | 调用身份、`Editing`，处理消息链或发送结果 |
| 延续 | `ContinuationContext` | 事件、回复、`Wait` |

出站 Hook 的 `c.EditingRef()` 返回正在编辑的消息句柄，发送时返回空串。

## 默认目标与回复配置

命令、平台事件与服务保留默认目标发送；缺少目标时返回 `NO_DEFAULT_TARGET`。账号事件、任务和订阅使用 `SendTo`、`Edit`、`Delete` 或显式平台动作。出站 Hook 的写操作由 Core 按既有规则拒绝。回调结束后，其 Context 和绑定的平台客户端共同失效。

以下示例使用已创建的插件 `p`：

```go
p.Command("hello").Handle(func(c *sdk.CommandContext) error {
    return c.Reply("Hello")
})
```

命令等消息处理回调中的 `c.Reply(text, more...)` 将文本与片段作为一条消息发送。

`Reply`、回调的自动回复和 `Stream` 使用当前会话的回复配置。`Send` 和 `SendTo` 缺省直接发送，首条回复的修饰仍可在后续 `Reply` 中使用。

需要管理员配置的富消息用 `c.Send(content, send.Options{ReplyConfig: true})`。开启 `ReplyConfig` 时，显式提及、引用和前缀也只在首条配置回复加入，转发阈值逐条生效。独立发送可用 `send.Options{Mention: true, Quote: true}`。

回复配置的协议字段见[按目标查询与预检出站消息](../message/outbound-messages.md#回复配置)。

## 绑定的平台客户端

`sdk.AdapterClient` 由 `CommandContext.Adapter()` / `EventContext.Adapter()` 绑定可信平台身份，复用 `Context.CallAction`、`core.action` 与 `adapter.action`。`ActionRequest.use_default_target` 仅供绑定客户端按已声明 scope 选取父调用默认会话或账号；声明、Schema、实例许可、出站 Hook 禁用与生命周期仍由现有链路执行。`sdk/action.Caller` 同时接受绑定客户端、Context 和后台 Client；Instance 的必需方法保持原有集合。
