# 在插件上登记回调和服务

命令的参数类型及顺序由回调函数决定，参数名默认取自回调，也可用 `Args` 指定。命令回调的 Context 写错时，`alonabot check` 和 `alonabot build` 报出文件与行号。文本匹配、正则、Raw 和定时任务写错时编译不过。

## 路径命令的可用性

路径命令可在 `Handle` 前调用 `AvailableWhen`，登记 `func(*sdk.AvailabilityContext) (bool, error)`。判断应只读，通过 `c.User()`、`c.Session()` 和提供方当前 Profile 查询业务状态。

`command.List` 先筛选胜出的路径、Profile 和静态权限，再按组件批量执行 `AvailableWhen`。路由的 `Rule` 只在派发时过滤事件，不影响命令列表。`AvailableWhen` 返回 `false, nil` 隐藏主名及别名，原冲突归属保持不变；任一判断出错，整个目录查询返回错误。判断中直接查询目录会触发循环错误。

主名和别名派发均在绑定参数前重新判断。不可用或出错时跳过 Handler；需要向调用方传递具体原因时返回 `*sdk.Error`。自动平台菜单只发布静态命令，即使动态命令登记了 `Menu()` 也会跳过。

## 命令参数与回调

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

## 命令组与权限

`CommandGroup` 通过 `Command` 和 `Group` 组织路径，通过 `Permission` 指定组权限。文本匹配、正则、Raw 或事件在插件或子插件上登记。如果依赖组权限，在这些路由上显式调用 `.Permission(...)`。`Router` 可接收 `Plugin` 或 `SubPlugin`。

## 定时任务

静态任务的 `Every` 返回 `*sdk.IntervalBuilder`，`Cron` 返回 `*sdk.CronBuilder`。需要时区时，用 `p.Cron(id, expr).Timezone(zone)`，或在动态任务中直接写 `job.Cron(ctx, expr, args, task.Timezone(zone))`。

`task.Key(key)` 仍可用于任一种触发器。

用 `Every`、`Cron` 或 `p.OnTask(task)` 登记任务，通过 `TaskContext.Event()` 读取调度载荷。

## 开发工具

开发此类插件时，`gopls` 须由 Go 1.27 或更新版本构建。较早构建的 `gopls` 会误报 `method must have no type parameters`。

发送选项、事件载荷与 Context 见[按回调选择 Context](callback-contexts.md)。

## 子插件的缺省权限

`SubPlugin.Permission` 为命令、文本匹配、Raw 和按钮设置缺省权限，这些路由的延续也遵循相同规则。SDK 在收集登记时读取最终设置，设置缺省权限与登记回调的先后顺序不影响结果。路由显式设置的权限优先。路径命令还可在 `CommandGroup` 上设置权限，嵌套命令组取最近的显式组权限。

```go
sub := p.Sub("notes").Permission(permission.Admin)
sub.OnButton(clear).Handle(clearNotes)
sub.OnButton(help).Permission(permission.Anyone).Handle(showHelp)
```

Core 按点击者的权限准入。示例中只有管理员能点击 `clear`，`help` 显式允许所有点击者。要允许所有点击者，显式设置 `.Permission(permission.Anyone)`，延续按钮同理。子插件没有设置缺省权限时，省略按钮权限仍允许所有点击者。

会话事件和 Service 使用自身声明的权限，账号事件和定时任务没有 Actor 权限要求。PreEvent、BeforeSend 和 AfterSend 的登记描述会携带子插件缺省权限，Core 执行这些 Hook 时不据此准入。

<a id="事件与入站-hook-迁移"></a>

## 事件与入站 Hook

### 消息事件

`p.OnMessage().Filter(filter)` 的回调使用 `*sdk.MessageContext`。`p.On(event.MessageCreated)` 的回调可接收 `*message.CreatedPayload` 并读取 `e.Chain.Text()`，也可用 `OnMessage`。

用 `.Rule(rule.NotCommand())` 只匹配尚未被命令层消费的消息。自定义 Rule 可读取 `c.CommandConsumed()`。

### 按钮点击

用 `p.OnButton(action)` 登记签发动作对应的点击回调，使用 `*sdk.ButtonContext`，可开启延续。按钮回调不提供 `.Priority(...)` 和 `c.StopPropagation()`。

### 入站 Hook

PreEvent 执行时命令尚未匹配。

- `p.PreEvent(event.MessageDeleted)` 和 `p.PreEvent(event.ButtonClicked)` 的回调只返回 `error`。用 `c.StopPropagation()` 拦截。
- `p.PreEvent(event.BotOnline)` 和 `p.PreEvent(event.BotOffline)` 的回调使用 `*sdk.AccountPreEventContext`。用返回值改写载荷，返回 nil 载荷沿用当前内容。

### 会话事件

普通事件回调可以省略载荷形参。对会话事件的组装器调用 `Continue()` 后，回调的第一个参数为 `*sdk.ContinuationContext`，载荷类型保留。将事件保存在变量中时让 Go 推导事件声明的具体类型。`event.Type` 可保存事件的通用描述，登记需要具体声明上的载荷类型。

`event.Event[T]` 的结果可直接用于 `On` 和 `PreEvent`。

会话事件的扩展载荷可省略目标，此时 `Reply` 返回 `NO_DEFAULT_TARGET`。

### 账号事件

`event.BotOnline`、`event.BotOffline`、`event.CommandMenuReady` 在 `p.OnAccount(...)` 上登记，使用 `*sdk.AccountContext`。账号事件没有触发者，非空权限会一直拒绝回调，因此不设置 `.Permission(...)`。

平台筛选使用 `.Rule(rule.FromAdapterIDs(...))`。

账号回调在当前调用内执行，不使用 `.Continue()`。需要向会话发消息时，用 `c.SendTo(session, content)` 显式指定目标。

### 登记示例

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

## 共享登记入口

`Scope` 可复用插件和子插件的命令、消息、定时、出站 Hook 和配置。需要调用泛型方法的辅助函数接收具体的 `*sdk.Plugin` 或 `*sdk.SubPlugin`。

## 登记工具和 HTTP 路由

### 工具

工具以短名开始登记，`Handle` 从处理函数推断输入和输出的 Go 类型。工具组装器需要一个处理函数，不能省略或传入无类型的 `nil`。要向指定插件开放写工具并保留确认策略，可写成：

```go
p.Tool("close_ticket").Description("Close a support ticket").Effect(tool.Write).
    DefaultPolicy(tool.DefaultConfirm).Access(tool.AccessAllowlist, "support-ui").
    Permission(permission.ChatAdmin).Handle(closeTicket)
```

`OperationSpec.DefaultPolicy` 使用 `tool.DefaultConfirm` 或 `tool.DefaultAllow`。读取生效策略时比较 `tool.PolicyConfirm` 或 `tool.PolicyAllow`。

### HTTP 路由

HTTP 路由以方法和组件内路径开始登记，`Handle` 接收标准库的 `http.Handler`。省略 `Auth` 时要求 Core 管理员会话。

```go
p.HTTP(http.MethodGet, "/settings").PageTitle("Settings").Handle(http.HandlerFunc(showSettings))
p.HTTP(http.MethodGet, "/assets/").Auth(web.AuthStatic).Handle(files)
```

子插件沿用根插件的 URL 前缀；Adapter 在 `RegisterHTTP(routes web.Registrar)` 内使用同一写法，可用 `PagePurpose(web.PageInstanceConfig)` 标记账号配置页。工具与 HTTP 启动时检查 `Handle`，缺少或重复调用时会报告工具名或路由的方法与路径。

<a id="迁移分类包的登记入口"></a>

## 分类包的登记入口

从插件或子插件调用登记方法。泛型参数由声明的静态类型推断，工具的输入和输出由 `Handle` 参数推断。声明仍可保存到变量中。

| 对象 | 登记方式 |
| --- | --- |
| 按钮 | `p.OnButton(action).Handle(fn)` |
| 动态任务 | `p.OnTask(t).Handle(fn)` |
| 订阅 | `p.Subscribe(e).Handle(fn)` |
| RPC | `p.RPC(method).Handle(fn)` |
| 流式 RPC | `p.RPCStream(stream).Handle(fn)` |
| 工具 | `p.Tool(name).Description(text).Handle(fn)` |
| HTTP | `p.HTTP(method, path).Handle(handler)` |
| Adapter HTTP | 在 `RegisterHTTP(routes web.Registrar)` 内用 `routes.HTTP(method, path).Handle(handler)` |
| 配置选项 | `p.ConfigOptions(name, fn)` |
| 修改阶段 | `p.AgentHook(hook.BeforeRun, id).Handle(fn)`，其他阶段依此类推 |
| 响应观察者 | `p.AgentObserver(hook.OnResponse, id).Handle(fn)` |
| 运行后观察者 | `p.AgentObserver(hook.AfterRun, id).Handle(fn)` |
| Goal Checker | `p.AgentHook(goal.Checker, id).Handle(fn)` |

### AgentHook 与 Goal Checker

修改阶段和 Goal Checker 通过 `AgentHook` 登记时，使用 `Priority`、`Optional`、`Handle`，固定允许 `@agent` 并启用受控重入。

需要自定义 RPC 选项时，用 `p.RPC(goal.Checker(id)).Handle(fn)` 登记，并按需显式设置 `.Access(rpc.AccessAllowlist, "@agent")` 和 `.Reentrant()`。

### RPC 回调

- 普通 RPC：`func(*sdk.RPCContext, In) (Out, error)`
- 流式 RPC：`func(*sdk.RPCContext, In, func(Delta) error) (Out, error)`

### 数据库迁移

SQLite 与 GORM 的 `Migrate`、`Migrations` 仍从各自的包调用。

<a id="声明函数改名"></a>

### 声明函数

| 包 | 声明函数 |
| --- | --- |
| `button` | `button.Button[T]` |
| `task` | `task.Task[T]` |
| `action` | `action.Action[P, R]` |
| `event` | `event.Event[T]` |
| `pubsub` | `pubsub.Topic[T]` |
| `permission` | `permission.Platform` |
| `message` | `message.ExtensionFormat[T]` |

<a id="替换旧根包入口"></a>

### 子包入口

| 包或调用对象 | 入口与用法 |
| --- | --- |
| `permission` | `permission.Permission` |
| `permission` | `permission.Anyone` |
| `permission` | `permission.User` |
| `permission` | `permission.Admin` |
| `permission` | `permission.ChatAdmin` |
| `permission` | `permission.PermissionName` |
| `event` | `event.Type` |
| `event` | `event.MessageFilter` |
| `event` | `event.MessageCreated` |
| `event` | `event.MessageEdited` |
| `event` | `event.MessageDeleted` |
| `event` | `event.ButtonClicked` |
| `event` | `event.MemberJoined` |
| `event` | `event.MemberLeft` |
| `event` | `event.ReactionAdded` |
| `event` | `event.BotOnline` |
| `event` | `event.BotOffline` |
| `event` | `event.CommandInvoked` |
| `event` | `event.CommandMenuReady` |
| `event` | `event.Event` |
| `rule` | `rule.Any` |
| `rule` | `rule.ToMe` |
| `rule` | `rule.NotCommand` |
| `send` | `send.Send` |
| `send` | `send.SendText` |
| `send` | `send.Options` |
| `send` | `send.Options{KeepSegmentIndexes: true}` |
| `send` | `send.Edit` |
| `send` | `send.Delete` |
| `c` | `c.GetSegments[message.ForwardSegment]()` |
| `c` | `c.GetSegments[message.ReferenceSegment]()` |
| `send` | `send.GetMessageFormats(ctx, sid)` |
| `c` | `c.GetMessageFormats(sid)` |
| `component` | `component.DataDir` |
| `component` | `component.PackageDir` |
| `config` | `config.ProfileOverrides` |
| `i18n` | `i18n.T` |

把实例写进会话 SID。账号动作用实例名作目标。直接发送并处理回执和错误。

把实例写进会话 SID。账号动作用实例名作目标。直接发送并处理回执和错误。

<a id="其他接口改名"></a>

### 接口与用途

| 接口 | 用途 |
| --- | --- |
| `tool.Authorize` | 策略允许时返回 nil，拒绝时报错，要求确认时询问用户 |
| `tool.RequireConfirmation` | 即使策略允许也询问用户，拒绝优先 |
| `command.SetMenu` | 操作平台命令菜单 |
| `command.GetMenu` | 操作平台命令菜单 |
| `command.DeleteMenu` | 操作平台命令菜单 |
| `command.MenuStatus` | 操作平台命令菜单 |
| `command.SyncMenu` | 操作平台命令菜单 |
| `CommandBuilder.NoUsage()` | 关闭参数错误时的用法回复，处理函数的回复照常发送 |
| `c.EditingRef()` | 返回正在编辑的消息句柄，发送时返回空串 |
| `command.Param.RawTail` | 标记接收剩余原文的参数，对应组装器的 `RawTail()` |
| `adapter.PlatformFileReader` | 读取平台文件的可选 Adapter 接口 |
| `Harness.TakeBackgroundSends()` | 取走后台发送记录，之后的调用只返回尚未取走的记录 |
| `Harness.WaitBackgroundSends(...)` | 取走后台发送记录，之后的调用只返回尚未取走的记录 |

<a id="移除的接口"></a>

### 登记与调用约定

#### 共用登记入口

共用非泛型登记入口时使用 `sdk.Scope`，其中包括 `HTTP` 和 `ConfigOptions`。传入 SDK 提供的 `*sdk.Plugin` 或 `*sdk.SubPlugin`，自定义登记器使用自己的接口。调用泛型登记方法时接收具体类型。Adapter 的 HTTP 回调仍接收 `web.Registrar`。

#### 事件

用 `event.Event[T]` 声明，直接将结果交给 `On` 或 `PreEvent`。

#### 平台动作

用 `Definition.Call` 获取 `Result.Value` 和 `Result.Raw`。

#### 扩展片段

用共享定义的 `Segment` 方法构造片段，用 `adapter.Handle` 登记并绑定扩展。

#### 受管连接

通过 `gormdb.Open` 访问受管连接。

#### 迁移账本

`sqlitedb`、`gormdb` 用各自的 `Migrations` 登记迁移，SDK 管理执行和账本。

#### 连接设置

SDK 在打开连接时回读并核对设置。

#### 迁移模式

在 manifest 的 `migration_mode` 中使用 `none`、`self` 或 `versioned`。

#### 菜单作用域

使用 `command` 包的 `MenuScopeType`、`MenuDefault`、`MenuChat`、`MenuAdministrators`、`MenuMember`。

#### RPC 能力

SDK 在登记和调用时协商所需的访问与重入能力。
