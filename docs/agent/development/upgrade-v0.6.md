# 升级到 v0.6

本页汇总从 v0.5 及更早版本升级到 v0.6 时，组件代码、配置、CLI 脚本和管理 API 调用方需要做的修改。参考文档只写现状，旧写法与新写法的对照统一放在这里；发布新的不兼容版本时另建对应的升级页，本页只在 v0.6 的迁移说明有误或遗漏时更新。

## 协议版本

协议版本为 **2.0**。升级时需配套构建 Core、插件、Adapter、Agent 和 WebUI；旧主版本在认证后收到 `FAILED_PRECONDITION: protocol major version mismatch`。Protobuf 包路径 `alonabot/v1` 和既有载荷 `schemaVersion=1` 保留。

## 登记入口

分类包的包级登记函数改为插件或子插件上的方法。

| 旧写法 | 新写法 |
| --- | --- |
| `button.On(p, action).Handle(fn)` | `p.OnButton(action).Handle(fn)` |
| `task.On(p, t).Handle(fn)` | `p.OnTask(t).Handle(fn)` |
| `pubsub.Subscribe(p, e).Handle(fn)` | `p.Subscribe(e).Handle(fn)` |
| `rpc.Register(p, method).Handle(fn)` | `p.RPC(method).Handle(fn)` |
| `rpc.RegisterStream(p, stream).Handle(fn)` | `p.RPCStream(stream).Handle(fn)` |
| `tool.Register(p, tool.Tool[In, Out]{Descriptor: d, Handler: fn})` | `p.Tool(name).Description(text).Handle(fn)` |
| `web.Register(p, route)` | `p.HTTP(method, path).Handle(handler)` |
| `options.Serve(p, name, fn)` | `p.ConfigOptions(name, fn)` |
| `hook.BeforeRun(p, id).Handle(fn)` 等修改阶段 | `p.AgentHook(hook.BeforeRun, id).Handle(fn)`，其他阶段依此类推 |
| `hook.OnResponse(p, id).Handle(fn)` | `p.AgentObserver(hook.OnResponse, id).Handle(fn)` |
| `hook.AfterRun(p, id).Handle(fn)` | `p.AgentObserver(hook.AfterRun, id).Handle(fn)` |
| `goal.Checker(p, id).Handle(fn)` | `p.AgentHook(goal.Checker, id).Handle(fn)` |

Adapter 的 HTTP 路由在 `RegisterHTTP(routes web.Registrar)` 内用 `routes.HTTP(method, path).Handle(handler)` 登记。

工具组装器需要一个处理函数来推断输入和输出。省略旧声明中的 `Handler` 或把它写成无类型的 `nil` 的写法不再适用。

### 命令组

原来在 `CommandGroup` 上登记的文本匹配、正则、Raw 或事件，改在插件或子插件上登记。如果依赖组权限，在原本继承组权限的路由上显式调用 `.Permission(...)`。

### 定时任务

静态任务的 `Every` 返回 `*sdk.IntervalBuilder`，`Cron` 返回 `*sdk.CronBuilder`。原来使用 `*sdk.ScheduleBuilder` 的变量按触发器拆开。

### 按钮权限

升级前省略按钮权限时，按钮没有权限要求。需要保留这一行为时，改用 `.Permission(permission.Anyone)`，延续按钮同理。

## 回调与 Context 类型

| 旧写法 | 新写法 |
| --- | --- |
| 文本与 Raw 回调的 `*sdk.CommandContext` | `*sdk.MessageContext` |
| 普通正则回调的 `*sdk.CommandContext` | `*sdk.RegexContext` |
| `c.IsChannel()` | `c.ChatType() == message.ChatChannel` |
| `sdk/bus` | `sdk/pubsub` |

文本、Raw、正则及其延续回调应删去空结构体形参。

Rule 应保持无副作用。原来在 Rule 中调用发送、查询、平台动作或 `StopPropagation()` 的代码，移到匹配后的 Handler。

从 `sdk/bus` 迁移时，按[按回调选择 Context](https://alonabot.github.io/docs/tutorial/messages#按回调选择-context) 修改回调和共享函数的参数。协议名称和投递语义保持原样。

读取旧存储中的场景字符串时，可用 `message.ChatNameOther`、`message.ChatNamePrivate`、`message.ChatNameGroup`、`message.ChatNameChannel` 匹配场景。

## 事件与入站 Hook

| 旧写法 | 新写法 |
| --- | --- |
| `p.On(event.MessageCreated).Filter(filter)`，回调使用 `*sdk.EventContext` | `p.OnMessage().Filter(filter)`，回调使用 `*sdk.MessageContext` |
| `p.On(event.MessageCreated)` 的回调调用 `c.Text()` | 接收 `*message.CreatedPayload` 并读取 `e.Chain.Text()`，或改用 `OnMessage` |
| 事件和延续回调调用 `c.CommandConsumed()` | `.Rule(rule.NotCommand())` |
| `p.On(event.BotOnline)`、`p.On(event.BotOffline)`、`p.On(event.CommandMenuReady)` | `p.OnAccount(...)`，使用 `*sdk.AccountContext` |
| `p.On(event.ButtonClicked)` | `p.OnButton(action)` |
| `button.On(p, action)` 回调使用 `*sdk.EventContext` | 使用 `*sdk.ButtonContext` |
| `p.PreEvent(event.MessageDeleted)` 或 `p.PreEvent(event.ButtonClicked)` 的回调返回载荷 | 回调只返回 `error`，用 `c.StopPropagation()` 拦截 |
| PreEvent 调用 `c.CommandConsumed()` | 删去该判断 |
| `p.PreEvent(event.BotOnline)` 或 `p.PreEvent(event.BotOffline)` 回调使用 `*sdk.PreEventContext` | `*sdk.AccountPreEventContext` |
| `event.Scheduled`、`sdk.Scheduled` | `Every`、`Cron` 或 `p.OnTask(task)`，通过 `TaskContext.Event()` 读取调度载荷 |
| `OperationSpec.DefaultPolicy: tool.PolicyConfirm` 或 `tool.PolicyAllow` | `tool.DefaultConfirm` 或 `tool.DefaultAllow` |

- `c.Text()`：也可保留 `p.On(event.MessageCreated)` 登记入口，只改载荷读取。
- `CommandConsumed`：自定义 Rule 仍可读取 `c.CommandConsumed()`。PreEvent 执行时命令尚未匹配。
- `OnButton`：登记签发动作对应的点击回调。
- `ButtonContext`：删去 `.Priority(...)` 和 `c.StopPropagation()`。按钮仍可开启延续。
- `AccountPreEventContext`：用返回值改写载荷，返回 nil 载荷沿用当前内容。
- `DefaultPolicy`：读取生效策略时继续比较 `tool.PolicyConfirm` 或 `tool.PolicyAllow`。

### 账号事件

账号事件没有触发者，给旧路由设置非空权限会一直拒绝回调。迁移到 `OnAccount` 时删去 `.Permission(...)`，平台筛选继续使用 `.Rule(rule.FromAdapterIDs(...))`。

账号回调在当前调用内执行，移除旧的 `.Continue()`。需要向会话发消息时，用 `c.SendTo(session, content)` 显式指定目标。

### 按钮与编辑事件

按钮事件改用 `ButtonClickedPayload.CallbackID`。编辑事件可读 `EditedPayload.Chain`，需要对照原文时由插件保存。

### 本地测试中的扩展事件

在 `plugintest` 中用 `h.Event(chat, user, definition, payload)` 投递 Adapter 扩展事件。原先用 `event.Type` 保存的声明直接保留 `event.Event[T](name, version)` 返回的 `event.Definition[T]`，并传入类型为 `T` 的载荷值。

## 声明函数

| 旧写法 | 新写法 |
| --- | --- |
| `button.Define[T]` | `button.Button[T]` |
| `task.Define[T]` | `task.Task[T]` |
| `action.Define[P, R]` | `action.Action[P, R]` |
| `event.Define[T]` | `event.Event[T]` |
| `pubsub.Define[T]` | `pubsub.Topic[T]` |
| `permission.Define` | `permission.Platform` |
| `message.DefineExtension[T]` | `message.ExtensionFormat[T]` |

## 根包入口

旧的根包入口改用对应子包。

| 旧写法 | 新写法 |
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
| `sdk.Via`、`send.Via`、`send.TargetOption` | 把实例写进会话 SID |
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

去掉 `Via` 后，账号动作用实例名作目标。

## 其他改名

| 旧写法 | 新写法 |
| --- | --- |
| `tool.Confirm` | `tool.Authorize` |
| `tool.ConfirmRequired` | `tool.RequireConfirmation` |
| `command.Set` | `command.SetMenu` |
| `command.Get` | `command.GetMenu` |
| `command.Delete` | `command.DeleteMenu` |
| `command.Status` | `command.MenuStatus` |
| `command.Sync` | `command.SyncMenu` |
| `CommandBuilder.Silent()` | `CommandBuilder.NoUsage()` |
| `c.Editing()` | `c.EditingRef()` |
| `command.Param.Variadic` | `command.Param.RawTail` |
| `adapter.MediaSource` | `adapter.PlatformFileReader` |
| `Harness.Background()` | `Harness.TakeBackgroundSends()` |
| `Harness.WaitBackground(...)` | `Harness.WaitBackgroundSends(...)` |

各接口的现行用途见[组件开发文档](https://alonabot.github.io/docs/tutorial/project)与 [SDK 包文档](https://pkg.go.dev/github.com/AlonaBot/AlonaBot/sdk)。

## 已移除接口

| 旧写法 | 新写法 |
| --- | --- |
| `sdk.Registrar` | 共用非泛型登记入口时使用 `sdk.Scope` |
| `event.AdapterEvent`、`Definition.Subscription()` | 用 `event.Event[T]` 声明，直接交给 `On` 或 `PreEvent` |
| `action.Definition.DecodeResult`、`action.Definition.CallRaw`、`action.FromRaw` | 用 `Definition.Call` 获取 `Result.Value` 和 `Result.Raw` |
| `message.FromFormat`、`adapter.ExtensionFrom` | 共享定义的 `Segment` 方法，用 `adapter.Handle` 登记并绑定扩展 |
| `gormdb.OpenSQLite` | `gormdb.Open` |
| `sqlitedb`、`gormdb` 的 `RunVersioned`、`AppliedMigrations`、`LedgerTable` | 各自的 `Migrations` |
| `sqlitedb.ReadPragmas`、`PragmaValues` | 无需替代，SDK 在打开连接时回读并核对设置 |
| `gormdb.ModeNone`、`ModeSelf`、`ModeVersioned` | manifest 的 `migration_mode`：`none`、`self` 或 `versioned` |
| `adapter.MenuScopeType`、`MenuDefault`、`MenuChat`、`MenuAdministrators`、`MenuMember` | `command` 包的同名类型和常量 |
| `rpc.CapabilityRoleAccess`、`rpc.CapabilityReentrant` | 无需替代，SDK 在登记和调用时协商所需能力 |
| `sdk.ErrNotImplemented` | `errcode.Unsupported.New(...)` |
| `descriptor.Encoding` | 匹配服务契约的 `rpc.JSON` 或 `rpc.Proto` |

- `sdk.Scope`：其中包括 `HTTP` 和 `ConfigOptions`。传入 SDK 提供的 `*sdk.Plugin` 或 `*sdk.SubPlugin`，自定义登记器使用自己的接口。调用泛型登记方法时接收具体类型。Adapter 的 HTTP 回调仍接收 `web.Registrar`。
- `Migrations`：SDK 管理执行和账本。
- `descriptor.Encoding`：原来读取它的调用方应按已知输入与输出 Schema 选择服务，再用对应的声明调用。

## 配置读取

移除通过 `p.ConfigRevision()` 或 `c.ConfigRevision()` 轮询修订的代码。使用 `Config()` 读取值，在 `OnConfigChanged` 中通过 `change.Old`、`change.New` 更新派生状态。热更新回调仍可用 `change.PreviousRevision` 与 `change.Revision` 关联本次变更。管理客户端通过配置 API 的 `active_revision` 检查并发编辑。见[热更新配置](https://alonabot.github.io/docs/tutorial/config#热更新配置)。

## 渲染客户端

迁移现有自建客户端时，用 `render.Image` 取代插件配置中的地址与 token、`client.New`、`client.Render` 和 `Close`。将服务设置集中保存在 Core，之后的图片发送仍用 `media.Image`。见[`sdk/render`](https://pkg.go.dev/github.com/AlonaBot/AlonaBot/sdk/render)。

## 出站消息与平台功能

| 旧写法 | 新写法 |
| --- | --- |
| `message.ImageURL(url).(message.ImageSegment)` | `message.ImageURL(url)` |
| `part := message.Text(text)` 后给 `part` 赋另一种片段 | `var part message.Segment = message.Text(text)` |
| `TextSegment.Format` 发送普通文本 | `message.Text("原文")` |
| `TextSegment.Format` 发送通用 Markdown | `message.Markdown("**原文**")` |

消息构造函数直接返回具体片段，可直接设置 `Caption` 等字段。接收 `media.Image`、`media.Video`、`media.File` 的结果时先检查 `err`，出错时片段为对应类型的零值。

已有富文本实体可继续通过 `message.TextSegment{Text: text, Entities: entities}` 发送。Telegram MarkdownV2 等平台方言通过对应 Adapter 声明的 Action 发送，方言参数留在该 Action 的载荷中。

平台功能的现行定义方式见[平台特有的事件和消息片段](https://alonabot.github.io/docs/develop/adapter-extensions#平台特有的事件和消息片段)。

## 已保存的消息链

升级后，SDK 读取旧的原生链 JSON（`type/value`）时会忽略文本中的 `Format` 字段并保留正文、实体和嵌套片段。旧二进制 Protobuf 链同样保留其余字段，原先由平台解析的正文按字面文本读取。重发保存过的类型化扩展时，先用扩展定义的 `Decode` 读取，再用 `Segment` 按当前 Schema 编码。组件若另存了 Protobuf JSON，需要在严格解码前移除旧 `format` 属性。

## Agent 模型配置

以下处理由配套 Agent 实现：模型配置迁移时将 `image_input: true` 换成 `input_modalities: [image]`，`false` 换成 `input_modalities: []`，删除旧键。

## 管理 API v1→v2

把客户端管理路径的版本段从 `v1` 改为 `v2`。v0.6 的 Core 只注册 v2 管理端点。当前版本见[管理 API](../../reference/management/api.md)。认证路径继续使用 `/api/auth/`。下表的路径省略版本前缀。

| 请求 | 旧写法（v1） | 新写法（v2） |
| --- | --- | --- |
| GET `/profiles/assignments` | `sessions` 每项有 `instance`、`session`、`profile` | `sessions` 每项为 `{"session":"tg1:group:-100123","profile":"work"}` |
| PUT `/profiles/assignments/sessions` | `{"instance":"tg1","session":"tg1:group:-100123","profile":"work"}` | `{"session":"tg1:group:-100123","profile":"work"}` |
| GET、PUT `/profiles/{id}/session-access` | `{"mode":"deny","sessions":[{"instance":"tg1","session":"tg1:group:-100123#45"}]}` | `{"mode":"deny","sessions":["tg1:group:-100123#45"]}` |
| GET `/chats` | 分页返回 `{chats,total}` | 以 `session` 为身份，新增 `adapter_id` |
| DELETE `/chats` | `?session=<sid>&instance=<实例>` | `?session=<sid>` |
| POST `/debug/adapters/call` | 会话调用分别传 `instance` 和 `to` 的 Target 对象 | 会话调用传 `"to":"tg1:group:-100123#45"`，账号调用传 `"instance":"tg1"` |
| POST `/debug/events` | 响应 `replies[].to` 为 Target 对象 | 回复用 `replies[].session`，另返回 `adapter_id` 和 `account_id` |
| `/core/admins` | 读取和修改管理员名单 | `GET /admins`，修改按身份调用 `add` 或 `remove` |
| `/core/command-prefixes` | 按账号区分前缀 | 为实例指定缺省配置文件，再经平台 API 保存前缀覆盖 |

- `/profiles/assignments`：`instances` 映射保留。设 `profile:null` 解除会话指派；实例缺省仍向 `/profiles/assignments/instances/{instance}` 提交 `{"profile":"work"}`。
- GET `/chats`：查询和响应字段保留，`instance_id` 与 `chat_type` 可用于展示；`adapter_id`（例如 `telegram`）让实例从配置移除后仍能得知会话所属平台。
- DELETE `/chats`：URL 编码完整 sid，Core 在同一事务内解绑并删除目录记录，即使对应实例已从配置移除。
- `/debug/adapters/call`：`to` 与 `instance` 同时出现、同时省略或与操作范围不符时返回 `INVALID_ARGUMENT`。
- `/debug/events`：保留请求格式 `{"event":<ProtoJSON>}`。

### CLI 与调试客户端

| 旧写法 | 新写法 |
| --- | --- |
| `alonabot profile assign work tg1 tg1:group:-100123` | `alonabot profile assign work tg1:group:-100123` |
| `alonabot profile unassign tg1 tg1:group:-100123` | `alonabot profile unassign tg1:group:-100123` |
| `alonabot adapter call tg1 <操作> --to '{"chatId":"group:-100123","threadId":"45"}'` | `alonabot adapter call <操作> --to 'tg1:group:-100123#45'` |
| `debug.Call.To` 为 Target 对象 | sid 字符串，`Instance` 仅用于账号 |

末参不含冒号时操作实例缺省，例如 `alonabot profile assign work tg1`。账号操作继续使用 `alonabot adapter call tg1 <操作>`。

标准操作的 `params` 与返回的 `payload` 保留 ProtoJSON，包括回执的 `Target`。`sdk/command.menu` 继续接收 `instance`，聊天菜单位置写在 `params.menu.scope.chatId`，格式为 `类型:会话ID`，省略话题。

### 从 v0.5.0 升级会话记录

Core 在状态库事务中迁移聊天目录、配置文件指派和黑白名单、全局会话拒绝、按钮令牌及命令菜单。新 SID 形如 `main:group:-100123#42`，消息句柄形如 `main:group:-100123#42/777`。全局会话拒绝仍使用平台作用域，例如 `telegram:group:-100123`。

已知类型取聊天目录或旧 OneBot 11、QQ 的场景前缀。未知类型的配置文件指派和准入条目转成四种类型的记录，保持原有准入范围。根据 Core 告警中的原值核对记录，删除多余项。未知类型的目录、按钮和菜单使用 `other`。

按钮的会话绑定不匹配时视为失效。旧目录的一个聊天只保存了最近观察到的实例，其他实例在下一条消息到达时各自登记。

来自 `core.chats` 的组件配置保留原值。SDK 读取基础配置或配置文件覆盖时，组件日志会指出需要重选的字段。组件作者应处理这些旧值，并自行迁移业务历史、定时任务及缓存中用作键的 SID 或消息句柄。

旧 OneBot 11 字符串偶尔恰好符合新语法，例如 `onebot11:group:9`，这会按名为 `onebot11` 的实例解析。

## 工具策略覆盖迁移

状态库迁移 5 把 `profile_tool` 的 `default` 覆盖并入 `tool_policy`。同插件同名的工具和操作合并时取最严格策略（deny > confirm > allow），合并结果优先于此前的全局策略。迁移清除已合并的 `default` 行，保留其他配置文件和软卸载组件的安装引用。

## 安装与旧 WebUI

从 Core 0.5 升级后，为使用协议 1 的插件、Agent、Adapter 和带入口进程的 WebUI 安装配套版本，步骤见[组件协议与升级](../../reference/management/components/installation.md#组件协议与升级)。

历史 Release 清理旁车后，旧 Core 的在线安装与更新需要先升级至采用此流程的版本，见[历史 Release 资产](../../reference/management/components/installation.md#历史-release-资产)。

如果曾使用写入 `ServiceSpec.tool` 的未发布协议 2 开发构建，按[路由快照恢复](../../reference/management/components/installation.md#路由快照恢复)处理。

脚本调用 `enable`、`restart`、`pin` 或 `reload` 时，删去原有的 `--yes`。

旧 WebUI 用新 Core 的 CLI 执行 `alonabot plugin update <WebUI ID> --archive <兼容归档> --yes`，详见[更新不兼容的 WebUI](../../reference/management/components/installation.md#更新不兼容的-webui)。客户端请求按[管理 API v1→v2](#管理-api-v1v2) 修改。
