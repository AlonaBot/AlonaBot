# 在插件上登记回调和服务

命令的参数类型及顺序由回调函数决定，参数名默认取自回调，也可用 `Args` 指定。命令回调的 Context 写错时，`alonabot check` 和 `alonabot build` 报出文件与行号。文本匹配、正则、Raw 和定时任务写错时编译不过。

路径命令可在 `Handle` 前调用 `AvailableWhen`，登记 `func(*sdk.AvailabilityContext) (bool, error)`。判断应只读，通过 `c.User()`、`c.Session()` 和提供方当前 Profile 查询业务状态。

`command.List` 先筛选胜出的路径、Profile 和静态权限，再按组件批量执行 `AvailableWhen`。路由的 `Rule` 只在派发时过滤事件，不影响命令列表。`AvailableWhen` 返回 `false, nil` 隐藏主名及别名，原冲突归属保持不变；任一判断出错，整个目录查询返回错误。判断中直接查询目录会触发循环错误。

主名和别名派发均在绑定参数前重新判断。不可用或出错时跳过 Handler；需要向调用方传递具体原因时返回 `*sdk.Error`。自动平台菜单只发布静态命令，即使动态命令登记了 `Menu()` 也会跳过。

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

发送选项、事件载荷与 Context 的迁移，见[按回调选择 Context](callback-contexts.md)。

## 子插件的缺省权限

`SubPlugin.Permission` 为命令、文本匹配、Raw 和按钮设置缺省权限，这些路由的延续也遵循相同规则。SDK 在收集登记时读取最终设置，设置缺省权限与登记回调的先后顺序不影响结果。路由显式设置的权限优先。路径命令还可在 `CommandGroup` 上设置权限，嵌套命令组取最近的显式组权限。

```go
sub := p.Sub("notes").Permission(permission.Admin)
sub.OnButton(clear).Handle(clearNotes)
sub.OnButton(help).Permission(permission.Anyone).Handle(showHelp)
```

Core 按点击者的权限准入。示例中只有管理员能点击 `clear`，`help` 显式允许所有点击者。升级前省略按钮权限时，按钮没有权限要求。需要保留这一行为时，改用 `.Permission(permission.Anyone)`，延续按钮同理。子插件没有设置缺省权限时，省略按钮权限仍允许所有点击者。

会话事件和 Service 使用自身声明的权限，账号事件和定时任务没有 Actor 权限要求。PreEvent、BeforeSend 和 AfterSend 的登记描述会携带子插件缺省权限，Core 执行这些 Hook 时不据此准入。

## 事件与入站 Hook 迁移

| 旧写法 | 新写法 |
| --- | --- |
| `p.On(event.MessageCreated).Filter(filter)`，回调使用 `*sdk.EventContext` | `p.OnMessage().Filter(filter)`，回调使用 `*sdk.MessageContext` |
| `p.On(event.MessageCreated)` 的回调调用 `c.Text()` | 保留登记入口，接收 `*message.CreatedPayload` 并读取 `e.Chain.Text()`，或改用 `OnMessage` |
| 事件和延续回调调用 `c.CommandConsumed()` | 用 `.Rule(rule.NotCommand())` 只匹配尚未被命令层消费的消息。自定义 Rule 仍可读取 `c.CommandConsumed()` |
| `p.On(event.BotOnline)`、`p.On(event.BotOffline)`、`p.On(event.CommandMenuReady)` | 在 `p.OnAccount(...)` 上登记，使用 `*sdk.AccountContext` |
| `p.On(event.ButtonClicked)` | 用 `p.OnButton(action)` 登记签发动作对应的点击回调 |
| `button.On(p, action)` 回调使用 `*sdk.EventContext` | 使用 `*sdk.ButtonContext`，删去 `.Priority(...)` 和 `c.StopPropagation()`。按钮仍可开启延续 |
| `p.PreEvent(event.MessageDeleted)` 或 `p.PreEvent(event.ButtonClicked)` 的回调返回载荷 | 回调只返回 `error`。用 `c.StopPropagation()` 拦截 |
| PreEvent 调用 `c.CommandConsumed()` | 删去该判断，PreEvent 执行时命令尚未匹配 |
| `p.PreEvent(event.BotOnline)` 或 `p.PreEvent(event.BotOffline)` 回调使用 `*sdk.PreEventContext` | 改用 `*sdk.AccountPreEventContext`。用返回值改写载荷，返回 nil 载荷沿用当前内容 |
| `event.Scheduled`、`sdk.Scheduled` | 用 `Every`、`Cron` 或 `p.OnTask(task)` 登记任务，通过 `TaskContext.Event()` 读取调度载荷 |
| `OperationSpec.DefaultPolicy: tool.PolicyConfirm` 或 `tool.PolicyAllow` | 使用 `tool.DefaultConfirm` 或 `tool.DefaultAllow`。读取生效策略时继续比较 `tool.PolicyConfirm` 或 `tool.PolicyAllow` |

普通事件回调可以省略载荷形参。对会话事件的组装器调用 `Continue()` 后，回调的第一个参数改为 `*sdk.ContinuationContext`，载荷类型保留。将事件保存在变量中时让 Go 推导事件声明的具体类型。`event.Type` 可保存事件的通用描述，登记需要具体声明上的载荷类型。`event.Event[T]` 的结果可直接用于 `On` 和 `PreEvent`。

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

`Scope` 可复用插件和子插件的命令、消息、定时、出站 Hook 和配置。需要调用泛型方法的辅助函数接收具体的 `*sdk.Plugin` 或 `*sdk.SubPlugin`。

## 登记工具和 HTTP 路由

工具以短名开始登记，`Handle` 从处理函数推断输入和输出的 Go 类型。要向指定插件开放写工具并保留确认策略，可写成：

```go
p.Tool("close_ticket").Description("Close a support ticket").Effect(tool.Write).
    DefaultPolicy(tool.DefaultConfirm).Access(tool.AccessAllowlist, "support-ui").
    Permission(permission.ChatAdmin).Handle(closeTicket)
```

HTTP 路由以方法和组件内路径开始登记，`Handle` 接收标准库的 `http.Handler`。省略 `Auth` 时要求 Core 管理员会话。

```go
p.HTTP(http.MethodGet, "/settings").PageTitle("Settings").Handle(http.HandlerFunc(showSettings))
p.HTTP(http.MethodGet, "/assets/").Auth(web.AuthStatic).Handle(files)
```

子插件沿用根插件的 URL 前缀；Adapter 在 `RegisterHTTP(routes web.Registrar)` 内使用同一写法，可用 `PagePurpose(web.PageInstanceConfig)` 标记账号配置页。工具与 HTTP 启动时检查 `Handle`，缺少或重复调用时会报告工具名或路由的方法与路径。

## 迁移分类包的登记入口

从插件或子插件调用登记方法。泛型参数由声明的静态类型推断，工具的输入和输出由 `Handle` 参数推断。声明仍可保存到变量中。

| 旧写法 | 新写法 |
| --- | --- |
| `button.On(p, action).Handle(fn)` | `p.OnButton(action).Handle(fn)` |
| `task.On(p, t).Handle(fn)` | `p.OnTask(t).Handle(fn)` |
| `pubsub.Subscribe(p, e).Handle(fn)` | `p.Subscribe(e).Handle(fn)` |
| `rpc.Register(p, method).Handle(fn)` | `p.RPC(method).Handle(fn)` |
| `rpc.RegisterStream(p, stream).Handle(fn)` | `p.RPCStream(stream).Handle(fn)` |
| `tool.Register(p, tool.Tool[In, Out]{Descriptor: d, Handler: fn})` | `p.Tool(name).Description(text).Handle(fn)` |
| `web.Register(p, route)` | `p.HTTP(method, path).Handle(handler)`。Adapter 在 `RegisterHTTP(routes web.Registrar)` 内用 `routes.HTTP(method, path).Handle(handler)` |
| `options.Serve(p, name, fn)` | `p.ConfigOptions(name, fn)` |
| `hook.BeforeRun(p, id).Handle(fn)` 等修改阶段 | `p.AgentHook(hook.BeforeRun, id).Handle(fn)`，其他阶段依此类推 |
| `hook.OnResponse(p, id).Handle(fn)`、`hook.AfterRun(p, id).Handle(fn)` | `p.AgentObserver(hook.OnResponse, id).Handle(fn)` 或 `p.AgentObserver(hook.AfterRun, id).Handle(fn)` |
| `goal.Checker(p, id).Handle(fn)` | `p.AgentHook(goal.Checker, id).Handle(fn)` |

修改阶段和 Goal Checker 通过 `AgentHook` 登记时，使用 `Priority`、`Optional`、`Handle`，固定允许 `@agent` 并启用受控重入。需要自定义 RPC 选项时，用 `p.RPC(goal.Checker(id)).Handle(fn)` 登记，并按需显式设置 `.Access(rpc.AccessAllowlist, "@agent")` 和 `.Reentrant()`。

工具组装器需要一个处理函数来推断输入和输出。省略旧声明中的 `Handler` 或把它写成无类型的 `nil` 的写法不再适用。普通和流式 RPC 回调分别沿用 `func(*sdk.RPCContext, In) (Out, error)` 与 `func(*sdk.RPCContext, In, func(Delta) error) (Out, error)`。

SQLite 与 GORM 的 `Migrate`、`Migrations` 仍从各自的包调用。

### 声明函数改名

| 旧名称 | 新名称 |
| --- | --- |
| `button.Define[T]` | `button.Button[T]` |
| `task.Define[T]` | `task.Task[T]` |
| `action.Define[P, R]` | `action.Action[P, R]` |
| `event.Define[T]` | `event.Event[T]` |
| `pubsub.Define[T]` | `pubsub.Topic[T]` |
| `permission.Define` | `permission.Platform` |
| `message.DefineExtension[T]` | `message.ExtensionFormat[T]` |

### 替换旧根包入口

| 旧入口 | 替代入口 |
| --- | --- |
| `sdk.Permission` | `permission.Permission` |
| `sdk.Anyone` | `permission.Anyone` |
| `sdk.User` | `permission.User` |
| `sdk.Admin` | `permission.Admin` |
| `sdk.ChatAdmin` | `permission.ChatAdmin` |
| `sdk.PermissionName` | `permission.PermissionName` |
| `sdk.EventType` | `event.Type` |
| `sdk.MessageFilter` | `event.MessageFilter` |
| `sdk.MessageCreated` | `event.MessageCreated` |
| `sdk.MessageEdited` | `event.MessageEdited` |
| `sdk.MessageDeleted` | `event.MessageDeleted` |
| `sdk.ButtonClicked` | `event.ButtonClicked` |
| `sdk.MemberJoined` | `event.MemberJoined` |
| `sdk.MemberLeft` | `event.MemberLeft` |
| `sdk.ReactionAdded` | `event.ReactionAdded` |
| `sdk.BotOnline` | `event.BotOnline` |
| `sdk.BotOffline` | `event.BotOffline` |
| `sdk.CommandInvoked` | `event.CommandInvoked` |
| `sdk.CommandMenuReady` | `event.CommandMenuReady` |
| `sdk.AdapterEvent` | `event.Event` |
| `sdk.Any` | `rule.Any` |
| `sdk.ToMe` | `rule.ToMe` |
| `sdk.NotCommand` | `rule.NotCommand` |
| `sdk.Send` | `send.Send` |
| `sdk.SendText` | `send.SendText` |
| `sdk.SendOption`、`send.Option` | `send.Options` |
| `sdk.Via`、`send.Via`、`send.TargetOption` | 把实例写进会话 SID。账号动作用实例名作目标 |
| `sdk.RequireOriginalSegmentIndexes()`、`send.RequireOriginalSegmentIndexes()` | `send.Options{KeepSegmentIndexes: true}` |
| `sdk.Edit` | `send.Edit` |
| `sdk.Delete` | `send.Delete` |
| `sdk.ReadNodes`、`send.ReadNodes`、`c.ReadNodes` | `c.GetSegments[message.ForwardSegment]()` 或 `c.GetSegments[message.ReferenceSegment]()` |
| `sdk.DescribeMessage`、`send.DescribeMessage`、`c.DescribeMessage` | `send.GetMessageFormats(ctx, sid)` 或 `c.GetMessageFormats(sid)` |
| `sdk.CheckMessage`、`send.CheckMessage`、`c.CheckMessage` | 直接发送并处理回执和错误 |
| `sdk.PluginDataDir` | `component.DataDir` |
| `sdk.PackageDir` | `component.PackageDir` |
| `sdk.ProfileOverrides` | `config.ProfileOverrides` |
| `sdk.T` | `i18n.T` |

### 其他接口改名

| 旧名称 | 新名称与用途 |
| --- | --- |
| `tool.Confirm` | `tool.Authorize`。策略允许时返回 nil，拒绝时报错，要求确认时询问用户 |
| `tool.ConfirmRequired` | `tool.RequireConfirmation`。即使策略允许也询问用户，拒绝优先 |
| `command.Set`、`command.Get`、`command.Delete`、`command.Status`、`command.Sync` | `command.SetMenu`、`command.GetMenu`、`command.DeleteMenu`、`command.MenuStatus`、`command.SyncMenu`。操作平台命令菜单 |
| `CommandBuilder.Silent()` | `CommandBuilder.NoUsage()`。关闭参数错误时的用法回复，处理函数的回复照常发送 |
| `c.Editing()` | `c.EditingRef()`。返回正在编辑的消息句柄，发送时返回空串 |
| `command.Param.Variadic` | `command.Param.RawTail`。标记接收剩余原文的参数，对应组装器的 `RawTail()` |
| `adapter.MediaSource` | `adapter.PlatformFileReader`。读取平台文件的可选 Adapter 接口 |
| `Harness.Background()`、`Harness.WaitBackground(...)` | `Harness.TakeBackgroundSends()`、`Harness.WaitBackgroundSends(...)`。取走后台发送记录，之后的调用只返回尚未取走的记录 |

### 移除的接口

| 旧入口 | 迁移方式 |
| --- | --- |
| `sdk.Registrar` | 共用非泛型登记入口时使用 `sdk.Scope`，其中包括 `HTTP` 和 `ConfigOptions`。传入 SDK 提供的 `*sdk.Plugin` 或 `*sdk.SubPlugin`，自定义登记器使用自己的接口。调用泛型登记方法时接收具体类型。Adapter 的 HTTP 回调仍接收 `web.Registrar` |
| `event.AdapterEvent`、`Definition.Subscription()` | 用 `event.Event[T]` 声明，直接将结果交给 `On` 或 `PreEvent` |
| `action.Definition.DecodeResult`、`action.Definition.CallRaw`、`action.FromRaw` | 用 `Definition.Call` 获取 `Result.Value` 和 `Result.Raw` |
| `message.FromFormat`、`adapter.ExtensionFrom` | 用共享定义的 `Segment` 方法构造片段，用 `adapter.Handle` 登记并绑定扩展 |
| `gormdb.OpenSQLite` | 通过 `gormdb.Open` 访问受管连接 |
| `sqlitedb`、`gormdb` 的 `RunVersioned`、`AppliedMigrations`、`LedgerTable` | 用各自的 `Migrations` 登记迁移，SDK 管理执行和账本 |
| `sqlitedb.ReadPragmas`、`PragmaValues` | SDK 在打开连接时回读并核对设置 |
| `gormdb.ModeNone`、`ModeSelf`、`ModeVersioned` | 在 manifest 的 `migration_mode` 中使用 `none`、`self` 或 `versioned` |
| `adapter.MenuScopeType`、`MenuDefault`、`MenuChat`、`MenuAdministrators`、`MenuMember` | 使用 `command` 包的同名类型和常量 |
| `rpc.CapabilityRoleAccess`、`rpc.CapabilityReentrant` | SDK 在登记和调用时协商所需能力 |
