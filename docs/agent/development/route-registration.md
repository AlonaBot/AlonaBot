# 登记命令、消息、事件和定时任务

命令的参数类型及顺序由回调函数决定，参数名默认取自回调，也可用 `Args` 指定。命令回调的 Context 写错时，`alonabot check` 和 `alonabot build` 报出文件与行号。文本匹配、正则、Raw 和定时任务写错时编译不过。

先把命令组装器存进变量再调用 `Handle` 时，检查无法确定之前是否调用过 `Continue()`，因此同时接受 `*sdk.CommandContext` 和 `*sdk.ContinuationContext`。两者写反会在插件启动登记时报错。写成一条链可以在构建时发现。

```go
p.Command("set").Handle(func(c *sdk.CommandContext, key string, times int) error {
    return c.Reply(fmt.Sprintf("%s: %d", key, times))
})
```

`Optional` 可为命名参数指定缺省值，`RawTail` 将剩余原文交给最后一个字符串参数。也可传入一个结构体参数，以字段声明顺序绑定输入。`arg` 标签可改名和以 `,raw` 保留尾部原文，`default` 标签指定缺省值。自动回复同样使用 `Handle`，回调返回 `(message.Content, error)`。

| 路由 | 普通回调 | `.Continue()` 回调 |
| --- | --- | --- |
| `Command` | `*sdk.CommandContext`，可跟命令参数 | `*sdk.ContinuationContext`，可跟命令参数 |
| `Keyword`、`StartsWith`、`EndsWith`、`FullMatch`、`Raw` | `*sdk.MessageContext` | `*sdk.ContinuationContext` |
| `Regex` | `*sdk.RegexContext` | `*sdk.ContinuationContext`，可加 `match []string` |

普通正则回调用 `c.Match()`。独立延续可从可选的第二个参数读捕获组，两种形式的下标 0 都是完整匹配。由旧 SDK 迁移时，文本与 Raw 的 `*sdk.CommandContext` 改为 `*sdk.MessageContext`，普通正则改为 `*sdk.RegexContext`。文本、Raw、正则及其延续回调应删去空结构体形参。

```go
p.Regex(`^roll (\d+)d(\d+)$`).Handle(func(c *sdk.RegexContext) error {
    match := c.Match()
    return c.Reply(match[1] + "d" + match[2])
})
```

`CommandGroup` 通过 `Command` 和 `Group` 组织路径，通过 `Permission` 指定组权限。原来在组上登记的文本匹配、正则、Raw 或事件，改在插件或子插件上登记。如果依赖组权限，在原本继承组权限的路由上显式调用 `.Permission(...)`。`Router` 可接收 `Plugin` 或 `SubPlugin`。

静态任务的 `Every` 返回 `*sdk.IntervalBuilder`，`Cron` 返回 `*sdk.CronBuilder`。原来使用 `*sdk.ScheduleBuilder` 的变量按触发器拆开。需要时区时，用 `p.Cron(id, expr).Timezone(zone)`，或在动态任务中直接写 `job.Cron(ctx, expr, args, task.Timezone(zone))`。`task.Key(key)` 仍可用于任一种触发器。

开发此类插件时，`gopls` 须由 Go 1.27 或更新版本构建。较早构建的 `gopls` 会误报 `method must have no type parameters`。

发送选项、事件载荷与 Context 的迁移，见[按回调选择 Context](contexts.md)。

## 事件与入站 Hook 迁移

| 旧写法 | 新写法 |
| --- | --- |
| `p.On(event.MessageCreated).Filter(filter)`，回调使用 `*sdk.EventContext` | `p.OnMessage().Filter(filter)`，回调使用 `*sdk.MessageContext` |
| `p.On(event.MessageCreated)` 的回调调用 `c.Text()` | 保留登记入口，接收 `*message.CreatedPayload` 并读取 `e.Chain.Text()`，或改用 `OnMessage` |
| 事件和延续回调调用 `c.CommandConsumed()` | 用 `.Rule(rule.NotCommand())` 只匹配尚未被命令层消费的消息。自定义 Rule 仍可读取 `c.CommandConsumed()` |
| `p.On(event.BotOnline)`、`p.On(event.BotOffline)`、`p.On(event.CommandMenuReady)` | 在 `p.OnAccount(...)` 上登记，使用 `*sdk.AccountContext` |
| `p.On(event.ButtonClicked)` | 用 `button.On(p, action)` 登记签发动作对应的点击回调 |
| `button.On(p, action)` 回调使用 `*sdk.EventContext` | 使用 `*sdk.ButtonContext`，删去 `.Priority(...)` 和 `c.StopPropagation()`。按钮仍可开启延续 |
| `p.PreEvent(event.MessageDeleted)` 或 `p.PreEvent(event.ButtonClicked)` 的回调返回载荷 | 回调只返回 `error`。用 `c.StopPropagation()` 拦截 |
| PreEvent 调用 `c.CommandConsumed()` | 删去该判断，PreEvent 执行时命令尚未匹配 |
| `p.PreEvent(event.BotOnline)` 或 `p.PreEvent(event.BotOffline)` 回调使用 `*sdk.PreEventContext` | 改用 `*sdk.AccountPreEventContext`。用返回值改写载荷，返回 nil 载荷沿用当前内容 |
| `event.Scheduled`、`sdk.Scheduled` | 用 `Every`、`Cron` 或 `task.On` 登记任务，通过 `TaskContext.Event()` 读取调度载荷 |
| `OperationSpec.DefaultPolicy: tool.PolicyConfirm` 或 `tool.PolicyAllow` | 使用 `tool.DefaultConfirm` 或 `tool.DefaultAllow`。读取生效策略时继续比较 `tool.PolicyConfirm` 或 `tool.PolicyAllow` |

普通事件回调可以省略载荷形参。对会话事件的组装器调用 `Continue()` 后，回调的第一个参数改为 `*sdk.ContinuationContext`，载荷类型保留。将事件保存在变量中时让 Go 推导事件声明的具体类型。`event.Type` 和兼容别名 `sdk.EventType` 可保存事件的通用描述，登记需要具体声明上的载荷类型。`event.Define[T]` 的结果及其 `Subscription()` 都可用于 `On` 和 `PreEvent`。

账号事件没有触发者，给旧路由设置非空权限会一直拒绝回调。迁移到 `OnAccount` 时删去 `.Permission(...)`，平台筛选继续使用 `.Rule(rule.FromAdapterIDs(...))`。账号回调在当前调用内执行，移除旧的 `.Continue()`。需要向会话发消息时，用 `c.SendTo(session, content)` 显式指定目标。会话事件的扩展载荷可省略目标，此时 `Reply` 返回 `NO_DEFAULT_TARGET`。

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

`Scope` 可复用插件和子插件的命令、消息、定时、出站 Hook、配置和分类包登记入口。辅助函数要调用泛型方法 `On`、`OnAccount` 或 `PreEvent` 时，接收具体的 `*sdk.Plugin` 或 `*sdk.SubPlugin`。
