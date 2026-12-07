# 登记命令、消息匹配和定时任务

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
