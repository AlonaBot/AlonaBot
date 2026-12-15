# 命令登记

本页说明路径命令与文本匹配的回调签名、参数推导、动态可用性、命令组权限和平台命令菜单，面向登记命令的插件作者。
更新时机：命令组装器、回调签名、参数绑定或菜单发布规则变化时。

命令的参数类型及顺序由回调函数决定，参数名默认取自回调，也可用 `Args` 指定。命令回调的 Context 写错时，`alonabot check` 和 `alonabot build` 报出文件与行号。文本匹配、正则、Raw 和定时任务写错时编译不过。匹配入口和链式选项见[匹配器](matchers.md)。

## 命令参数与回调

先把命令组装器存进变量再调用 `Handle` 时，检查无法确定之前是否调用过 `Continue()`，因此同时接受 `*sdk.CommandContext` 和 `*sdk.ContinuationContext`。两者写反会在插件启动登记时报错。写成一条链可以在构建时发现。

```go
p.Command("set").Handle(func(c *sdk.CommandContext, key string, times int) error {
    return c.Reply(fmt.Sprintf("%s: %d", key, times))
})
```

`Optional` 可为命名参数指定缺省值，`RawTail` 将剩余原文交给最后一个字符串参数，对应参数在 `command.Param.RawTail` 上标记。也可传入一个结构体参数，以字段声明顺序绑定输入。`arg` 标签可改名和以 `,raw` 保留尾部原文，`default` 标签指定缺省值。自动回复同样使用 `Handle`，回调返回 `(message.Content, error)`。

`CommandBuilder.NoUsage()` 关闭参数错误时的用法回复，处理函数的回复照常发送。

| 路由 | 普通回调 | `.Continue()` 回调 |
| --- | --- | --- |
| `Command` | `*sdk.CommandContext`，可跟命令参数 | `*sdk.ContinuationContext`，可跟命令参数 |
| `Keyword` | `*sdk.MessageContext` | `*sdk.ContinuationContext` |
| `StartsWith` | `*sdk.MessageContext` | `*sdk.ContinuationContext` |
| `EndsWith` | `*sdk.MessageContext` | `*sdk.ContinuationContext` |
| `FullMatch` | `*sdk.MessageContext` | `*sdk.ContinuationContext` |
| `Raw` | `*sdk.MessageContext` | `*sdk.ContinuationContext` |
| `Regex` | `*sdk.RegexContext` | `*sdk.ContinuationContext`，可加 `match []string` |

## 正则匹配

普通正则回调用 `c.Match()`。独立延续可从可选的第二个参数读捕获组，两种形式的下标 0 都是完整匹配。文本、Raw、正则及其延续回调不接收空结构体形参。

```go
p.Regex(`^roll (\d+)d(\d+)$`).Handle(func(c *sdk.RegexContext) error {
    match := c.Match()
    return c.Reply(match[1] + "d" + match[2])
})
```

## 路径命令的可用性

路径命令可在 `Handle` 前调用 `AvailableWhen`，登记 `func(*sdk.AvailabilityContext) (bool, error)`。判断应只读，通过 `c.User()`、`c.Session()` 和提供方当前 Profile 查询业务状态。

`command.List` 先筛选胜出的路径、Profile 和静态权限，再按组件批量执行 `AvailableWhen`。路由的 `Rule` 只在派发时过滤事件，不影响命令列表。`AvailableWhen` 返回 `false, nil` 隐藏主名及别名，原冲突归属保持不变；任一判断出错，整个目录查询返回错误。判断中直接查询目录会触发循环错误。

主名和别名派发均在绑定参数前重新判断。不可用或出错时跳过 Handler；需要向调用方传递具体原因时返回 `*sdk.Error`。自动平台菜单只发布静态命令，即使动态命令登记了 `Menu()` 也会跳过。

## 命令组与权限

`CommandGroup` 通过 `Command` 和 `Group` 组织路径，通过 `Permission` 指定组权限。文本匹配、正则、Raw 或事件在插件或子插件上登记。如果依赖组权限，在这些路由上显式调用 `.Permission(...)`。`Router` 可接收 `Plugin` 或 `SubPlugin`。子插件的缺省权限见[权限](permissions.md#子插件的缺省权限)。旧版本在命令组上登记的其他路由见[升级到 v0.6](../../agent/development/upgrade-v0.6.md#命令组)。

## 平台命令菜单

路径命令通过 `Menu()` 参与菜单发布。Core 使用生效的主名称，要求它只有一个词且在命令索引中胜出。管理员改名后重新按该条件判断。发布还取决于会话是否启用 `/` 前缀、命令和会话的权限策略、Profile 是否启用、Adapter 实例准入，以及平台是否支持菜单同步。

`command.SetMenu`、`command.GetMenu`、`command.DeleteMenu`、`command.MenuStatus` 和 `command.SyncMenu` 操作平台命令菜单。菜单作用域的取值见[SDK 具名取值](named-values.md#命令菜单)，协议见[命令菜单协议](../protocol/command-menu.md)。
