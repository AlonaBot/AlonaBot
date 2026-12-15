# 事件登记

本页说明消息事件、按钮点击、会话事件、账号事件和入站 Hook 的登记方式与回调类型，面向订阅平台事件的插件作者。
更新时机：事件登记入口、回调 Context 或载荷类型变化时。

## 消息事件

`p.OnMessage().Filter(filter)` 的回调使用 `*sdk.MessageContext`。`p.On(event.MessageCreated)` 的回调可接收 `*message.CreatedPayload` 并读取 `e.Chain.Text()`，也可用 `OnMessage`。

按命令消费状态或平台筛选消息见[消息过滤与 Rule](message-filters.md)。

## 按钮点击

用 `p.OnButton(action)` 登记签发动作对应的点击回调，使用 `*sdk.ButtonContext`，可开启延续。按钮回调不提供 `.Priority(...)` 和 `c.StopPropagation()`。

## 入站 Hook

PreEvent 执行时命令尚未匹配。

- `p.PreEvent(event.MessageDeleted)` 和 `p.PreEvent(event.ButtonClicked)` 的回调只返回 `error`。用 `c.StopPropagation()` 拦截。
- `p.PreEvent(event.BotOnline)` 和 `p.PreEvent(event.BotOffline)` 的回调使用 `*sdk.AccountPreEventContext`。用返回值改写载荷，返回 nil 载荷沿用当前内容。

## 会话事件

普通事件回调可以省略载荷形参。对会话事件的组装器调用 `Continue()` 后，回调的第一个参数为 `*sdk.ContinuationContext`，载荷类型保留。将事件保存在变量中时让 Go 推导事件声明的具体类型。`event.Type` 可保存事件的通用描述，登记需要具体声明上的载荷类型。

`event.Event[T]` 的结果可直接用于 `On` 和 `PreEvent`。

会话事件的扩展载荷可省略目标，此时 `Reply` 返回 `NO_DEFAULT_TARGET`。

## 账号事件

`event.BotOnline`、`event.BotOffline`、`event.CommandMenuReady` 在 `p.OnAccount(...)` 上登记，使用 `*sdk.AccountContext`。账号事件没有触发者，非空权限会一直拒绝回调，因此不设置 `.Permission(...)`。

平台筛选使用 `.Rule(rule.FromAdapterIDs(...))`。

账号回调在当前调用内执行，不使用 `.Continue()`。需要向会话发消息时，用 `c.SendTo(session, content)` 显式指定目标。

## 登记示例

```go
p.OnMessage().Filter(event.MessageFilter{ToMe: true}).Rule(rule.NotCommand()).
    Handle(func(c *sdk.MessageContext) error { return c.Reply(c.Text()) })

p.OnAccount(event.BotOnline).Rule(rule.FromAdapterIDs("telegram")).
    Handle(func(c *sdk.AccountContext, e *message.BotOnlinePayload) error {
        c.Logger().Info("Bot is online", "instance", c.Instance(), "account", e.AccountID)
        return nil
    })

p.PreEvent(event.MessageDeleted).Handle(func(c *sdk.PreEventContext, e *message.DeletedPayload) error {
    if len(e.PlatformMessageIDs) == 0 {
        c.StopPropagation()
    }
    return nil
})
```

## 按钮与编辑事件载荷

按钮事件使用 `ButtonClickedPayload.CallbackID`。编辑事件可读 `EditedPayload.Chain`，需要对照原文时由插件保存。
