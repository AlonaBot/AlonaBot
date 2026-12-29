## [0.6.0] - 2026-12-09

本版本将组件协议升至 2.0，Admin API 升至主版本 2，并调整了大量 SDK 源码接口。从 0.5.0 升级时，先按下方 Changed 与 Removed 迁移插件和 Adapter 源码并用新 SDK 重新构建，再将官方组件更新到配套版本。

### Added

- Core 可以嵌入 Go 程序运行：`embedded.New()` 链式装配插件、Adapter、WebUI、数据目录与账号配置，主程序调用 `Run()`，可用 `Console()` 开启终端对话；已有应用调用 `Start(ctx)` 自行管理生命周期，并通过 `Core.Handler()` 挂载公开组件路由和媒体。 ([#427](https://github.com/AlonaBot/AlonaBot/pull/427))
- `adapter.NewBot` 可在 Go 程序中脱离 Core 直接启动一个平台账号，按会话发送消息、接收事件回调并持久化游标；配置 `Listen(addr, token)` 后还可通过 HTTP 发送通知、调用平台动作或接收平台回调。 ([#425](https://github.com/AlonaBot/AlonaBot/pull/425))
- 插件与 Adapter 可以用普通的 `go build` 构建并启动。组件资源可省略、用 `component.Metadata` 传入，或用 `component.FromFS` 读取现有工程资源；独立运行的 Bot 按 Adapter 的账号 Schema 补默认值并校验。见[普通 Go 构建的组件资源](https://alonabot.github.io/docs/tutorial/embedded#普通-go-构建的组件资源)。 ([#426](https://github.com/AlonaBot/AlonaBot/pull/426))
- Core 把命令、事件、定时任务和派生调用记录为调用步骤，保存在独立的追踪库中。用新 SDK 重新构建组件后，回调中用默认 `slog` 或 `log.Print` 写的日志自动归到当前调用，无需传递 context；Core 自身的日志也自动关联当前步骤。追踪跟随日志文件开关，原始日志与追踪库各占一份 `log.file.max_total`。见[调用追踪](https://github.com/AlonaBot/AlonaBot/blob/v0.7.0/docs/agent/architecture/observability.md#调用追踪)。 ([#409](https://github.com/AlonaBot/AlonaBot/pull/409), [#431](https://github.com/AlonaBot/AlonaBot/pull/431), [#432](https://github.com/AlonaBot/AlonaBot/pull/432), [#433](https://github.com/AlonaBot/AlonaBot/pull/433))
- 管理 API 提供原始日志与调用追踪两种视图，支持前后翻页、定位到步骤和断线续传的实时更新。见[追踪查询与实时更新](../../docs/reference/management/observability/traces.md)。 ([#410](https://github.com/AlonaBot/AlonaBot/pull/410))
- 插件可用 `sdk/render.Image` 把 HTML、Markdown 或模板渲染成图片，再通过 `media.Image` 发送。渲染服务的地址和 token 在 Core 设置中统一填写，修改后下一次渲染生效。见[渲染图片](https://pkg.go.dev/github.com/AlonaBot/AlonaBot/sdk/render)。 ([#406](https://github.com/AlonaBot/AlonaBot/pull/406))
- Core 实现服务发现、`@agent` 授权、受控重入与流式 RPC。插件可用 `rpc.Discover` 按 Schema 查找可调用的服务，查询不会唤醒休眠组件；RPC 可用 `Reentrant()` 允许在调用链中重入，用 `Optional()` 让调用方在服务不可用时跳过。此前注册 Agent 钩子的插件激活时会报告 `Unsupported`。 ([#369](https://github.com/AlonaBot/AlonaBot/pull/369))
- Agent 钩子可读取所在会话、历史键与人格，运行结果列出按序输入、投递结果和是否写入历史；新增 `llm.Embed` 向量化契约。 ([#373](https://github.com/AlonaBot/AlonaBot/pull/373))
- 插件管理页可调用 `core.profile.replace_field`，在重命名或删除被引用的值时批量替换 Profile 字段引用；插件用 `web.AdminGrant(r)` 读取本次管理请求的凭证。管理 API 新增 `DELETE /api/v2/chats?session=<sid>` 删除会话目录条目。 ([#379](https://github.com/AlonaBot/AlonaBot/pull/379))
- `GET /api/v2/chats` 的每条会话返回所属平台 `adapter_id`，机器人实例从配置移除后，管理界面仍能识别会话平台。 ([#408](https://github.com/AlonaBot/AlonaBot/pull/408))
- Adapter 可用 `message.ExtensionFormat`、`event.Event`、`action.Action`、`permission.Platform` 在共享包中定义平台功能，并用标准事件构造器上报事件；`Receipt` 汇总完整的物理发送回执，`Descriptor.Validate` 在启动前汇总声明错误。见[在共享包定义平台功能](https://alonabot.github.io/docs/develop/adapter-extensions#平台特有的事件和消息片段)。 ([#385](https://github.com/AlonaBot/AlonaBot/pull/385))
- 平台扩展格式和扩展事件可以直接携带媒体、引用、按钮与消息链，Schema 中用 `x-alonabot-resource` 标注资源字段，Core 负责授权与转换。编辑消息支持替换为一条已声明的扩展及可选按钮。见[原生扩展资源](../../docs/reference/message/model.md#原生扩展资源)。 ([#387](https://github.com/AlonaBot/AlonaBot/pull/387), [#400](https://github.com/AlonaBot/AlonaBot/pull/400))
- `rule.FromAdapters` 与 `rule.FromAdapterIDs` 只匹配来自指定平台的消息，可与 `rule.Any` 组合。 ([#384](https://github.com/AlonaBot/AlonaBot/pull/384))
- 组件可在 `Plugin.OnActivated` 后同步动态操作，并用 `tool.OperationPolicies` 读取当前会话的策略、过滤已拒绝的操作。组件撤回的操作会从工具策略目录中移除。 ([#392](https://github.com/AlonaBot/AlonaBot/pull/392), [#394](https://github.com/AlonaBot/AlonaBot/pull/394))

### Changed

- **协议升级至 2.0**：使用协议 1 的插件、Adapter、Agent 和带后台进程的 WebUI 需要更新到配套版本。Core 在启动或替换组件前检查协议版本，不兼容时报告 `FAILED_PRECONDITION` 并说明所需更新；单个组件被拒绝时，其他组件和 Core 继续运行，更新保留数据。协议移除 `ServiceSpec.tool` 字段和 `HEARTBEAT` 帧，编号保留不复用。见[组件协议与升级](../../docs/reference/management/components/installation.md#组件协议与升级)。 ([#387](https://github.com/AlonaBot/AlonaBot/pull/387), [#400](https://github.com/AlonaBot/AlonaBot/pull/400))
- **Admin API 升至主版本 2**（`admin_api_major: 2`）：管理请求改用 `/api/v2/`，登录仍用 `/api/auth/`。配置文件指派、名单和会话目录删除只传会话字符串，`profile assign`、`profile unassign` 和 `adapter call --to` 同样只写会话字符串。升级后请[通过命令行更新旧 WebUI](../../docs/reference/management/components/installation.md#更新不兼容的-webui)，接口对照见[管理会话迁移](https://github.com/AlonaBot/AlonaBot/blob/v0.7.0/docs/agent/development/upgrade-v0.6.md#管理-api-v1v2)。 ([#403](https://github.com/AlonaBot/AlonaBot/pull/403))
- **会话格式变更**：会话改写为 `实例:类型:会话ID[#话题]`，消息句柄改为 `会话/消息ID`。Core 升级时迁移已保存的会话策略，类型无法确定时记录警告。组件作者须迁移自有数据中的会话键、消息句柄和定时目标，并为旧 `core.chats` 配置提供重新选择的入口。发送选项 `sdk.Via(实例)` 已移除，目标实例写在会话中；账号动作直接传实例名。见[从 v0.5.0 升级会话记录](https://github.com/AlonaBot/AlonaBot/blob/v0.7.0/docs/agent/development/upgrade-v0.6.md#从-v050-升级会话记录)。 ([#401](https://github.com/AlonaBot/AlonaBot/pull/401))
- **发送行为变更**：`Send` 和 `SendTo` 默认直接发送，不再自动套用管理员的回复配置；需要时改用 `Reply`，或传入 `send.Options{ReplyConfig: true}`。自动回复和流式回复仍使用这份配置。 ([#401](https://github.com/AlonaBot/AlonaBot/pull/401))
- **按钮权限变更**：普通按钮和延续按钮省略权限时继承子插件的缺省权限，原来任何人可点的按钮可能只允许有相应权限的用户点击。需要保留原行为时，在按钮上显式写 `.Permission(permission.Anyone)`。见[子插件的缺省权限](https://alonabot.github.io/docs/advanced/subplugins#给整个子插件设权限)。 ([#405](https://github.com/AlonaBot/AlonaBot/pull/405))
- **SDK 源码接口变更：登记入口**。按钮、动态任务、订阅、RPC、工具、HTTP、配置选项和 Agent 钩子改为在插件或子插件上登记，原根包别名与包装改用对应子包。旧写法与新写法对照见[迁移分类包的登记入口](https://github.com/AlonaBot/AlonaBot/blob/v0.7.0/docs/agent/development/upgrade-v0.6.md#登记入口)和[替换旧根包入口](https://github.com/AlonaBot/AlonaBot/blob/v0.7.0/docs/agent/development/upgrade-v0.6.md#根包入口)： ([#390](https://github.com/AlonaBot/AlonaBot/pull/390), [#399](https://github.com/AlonaBot/AlonaBot/pull/399))
  - `sdk/service` 改为 `sdk/rpc`：`service.Serve(p, spec).Handle(fn)` 改为 `p.RPC(method).Handle(fn)`，流式服务用 `p.RPCStream(stream).Handle(fn)`，回调参数由 `*sdk.ServiceContext` 改为 `*sdk.RPCContext`。
  - 工具从服务声明中独立出来：`service.Serve(...).Tool(desc, policy).Effect(e)` 改为 `p.Tool(name).Description(desc).Effect(e).DefaultPolicy(policy).Handle(fn)`，回调参数为 `*sdk.ToolContext`；同一能力仍需普通 RPC 时另用 `p.RPC` 登记。工具策略继续使用 `plugin_id/name`。
  - HTTP 路由 `p.Route(method, path).Page(title).Public(mode).Handle(h)` 改为 `p.HTTP(method, path).PageTitle(title).Auth(mode).Handle(h)`。
  - `sdk/tool.ConfirmRequired` 改名为 `sdk/tool.RequireConfirmation`；动态操作的缺省策略改用 `tool.DefaultAllow` 或 `tool.DefaultConfirm`。
  - 共享的类型化事件与权限定义改用 `sdk/event.Event` 与 `sdk/permission.Platform`。
- **SDK 源码接口变更：回调类型**。文本匹配和 Raw 回调改用 `*sdk.MessageContext`，正则回调用 `*sdk.RegexContext` 的 `Match()` 读取捕获组，并删去空结构体形参。事件和 PreEvent 回调在编译时核对 Context 与载荷类型：消息过滤改用 `OnMessage().Filter(...)`，账号事件改用 `OnAccount`，按钮点击回调改用 `*sdk.ButtonContext`。原来登记在命令组上的非路径路由移到插件或子插件。见[事件与入站 Hook 迁移](https://github.com/AlonaBot/AlonaBot/blob/v0.7.0/docs/agent/development/upgrade-v0.6.md#事件与入站-hook)。 ([#397](https://github.com/AlonaBot/AlonaBot/pull/397), [#398](https://github.com/AlonaBot/AlonaBot/pull/398))
- **SDK 源码接口变更：消息**。消息和媒体构造函数直接返回具体片段类型，删去构造后的类型断言；同一变量要保存不同片段时声明为 `message.Segment`。读取转发或引用内容的 `ReadNodes` 改为 `c.GetSegments[message.ForwardSegment]()` 或 `c.GetSegments[message.ReferenceSegment]()`，只读到一部分时同时返回已读内容和错误。`sdk.DescribeMessage` 改为 `GetMessageFormats(sid)`；`sdk.RequireOriginalSegmentIndexes()` 改为 `send.Options{KeepSegmentIndexes: true}`。见[出站消息](https://github.com/AlonaBot/AlonaBot/blob/v0.7.0/docs/agent/development/upgrade-v0.6.md#出站消息与平台功能)。 ([#401](https://github.com/AlonaBot/AlonaBot/pull/401), [#402](https://github.com/AlonaBot/AlonaBot/pull/402), [#407](https://github.com/AlonaBot/AlonaBot/pull/407))
- **SDK 源码接口变更：测试**。`plugintest.Start(t, opts...)` 改为 `plugintest.New(t).Plugin(p)...Start()`，原选项改用同名方法。`Harness.Event` 从事件声明推导载荷类型，注入标准消息和按钮点击分别使用 `Harness.Message` 和 `Harness.Click`。 ([#402](https://github.com/AlonaBot/AlonaBot/pull/402), [#424](https://github.com/AlonaBot/AlonaBot/pull/424))
- **SDK 错误处理变更**：发送等操作返回的错误保留原始原因，`err.(*errcode.Error)` 直接断言可能失败。改用 `errcode.Of(err)` 读取错误码，需要详情时用 `errors.As`。 ([#390](https://github.com/AlonaBot/AlonaBot/pull/390))
- **Adapter SDK 源码接口变更**：Adapter 通过 `Registry[I]` 绑定定义，`Adapter[I].Start` 返回实例类型 `I`。`Instance.Send` 迁移到标准 Sender 或 `ChainSender`，手写预检和平台动作迁移到 `WithCheck` 和 `HandleAction`，托管 HTTP 路由在 `adapter.HTTPRegistrar` 的启动回调中登记。通用 Markdown 与回复前缀改由 Core 统一渲染。见[注册 Adapter 实现](https://alonabot.github.io/docs/develop/adapter)。 ([#386](https://github.com/AlonaBot/AlonaBot/pull/386))
- **Agent 钩子契约变更**：请求视图的 `System` 改为 `Persona`，只包含当前人格的原始提示词；Agent 与插件注入的段落按模型接收顺序列在 `Injections` 中，可用 `Injection(pluginID, key)` 读取单段、用 `SystemText()` 取得拼接结果。钩子只能替换本次请求的人格，不能改写整段系统提示词。 ([#377](https://github.com/AlonaBot/AlonaBot/pull/377))
- **库模式入口变更**：库模式从模块根包移到 `github.com/AlonaBot/AlonaBot/embedded`，并改用建造者。`alonabot.Run(opts...)`、`alonabot.Start(ctx, opts...)` 改为 `embedded.New()...Run()` 或 `.Start(ctx)`，原选项函数改用同名方法。 ([#376](https://github.com/AlonaBot/AlonaBot/pull/376), [#427](https://github.com/AlonaBot/AlonaBot/pull/427))
- SDK 中取值固定的字段改为具名类型并提供常量，如 `llm.Role`、`tool.Policy`、`command.Mode`、`message.CommandResult`；赋值字符串变量的代码需改用对应常量或做类型转换。 ([#375](https://github.com/AlonaBot/AlonaBot/pull/375))
- `default` 配置文件与全局工具策略共用一份覆盖，升级时自动迁移已有覆盖，同名工具与操作取更严格的策略；命令策略只作用于命令路由。 ([#392](https://github.com/AlonaBot/AlonaBot/pull/392))
- 根目录的 `docker-compose.yml` 默认使用 `latest` 镜像，需要固定版本时手动改为具体标签。 ([#372](https://github.com/AlonaBot/AlonaBot/pull/372))

### Removed

- **SDK 不兼容变更**：移除 `message.FormatMarkdown`、`message.FormatPlain`、`message.TextFormat` 和 `TextSegment.Format`。普通文本用 `message.Text("原文")`，通用 Markdown 用 `message.Markdown("**原文**")`，Telegram MarkdownV2 等平台方言通过对应 Adapter 的动作发送。旧消息数据仍可读取，正文保留。 ([#404](https://github.com/AlonaBot/AlonaBot/pull/404))
- **SDK 不兼容变更**：移除插件和各 Context 的 `ConfigRevision()`，用 `Config()` 读取配置、用 `OnConfigChanged` 响应热更新。服务发现结果不再包含 `Encoding`，调用方按服务 Schema 筛选。见[配置变更](https://github.com/AlonaBot/AlonaBot/blob/v0.7.0/docs/agent/development/upgrade-v0.6.md#配置读取)。 ([#402](https://github.com/AlonaBot/AlonaBot/pull/402))
- **SDK 不兼容变更**：移除 `sdk.CheckMessage` 发送前预检，插件直接发送并处理回执与错误，Adapter 在投递前仍检查消息组合。移除 `event.Scheduled` 和 `sdk.Scheduled` 订阅声明，定时任务仍可读取调度载荷。 ([#398](https://github.com/AlonaBot/AlonaBot/pull/398), [#401](https://github.com/AlonaBot/AlonaBot/pull/401))
- 移除 Admin API v1，包括 `/core/admins`；管理员名单改用 `GET /api/v2/admins`、`POST /api/v2/admins/add` 和 `POST /api/v2/admins/remove`。 ([#403](https://github.com/AlonaBot/AlonaBot/pull/403))
- `enable`、`restart`、`pin` 和 `reload` 命令去掉 `--yes`；批准外部迁移仍使用 `--manual-migration-approved`。 ([#400](https://github.com/AlonaBot/AlonaBot/pull/400))

### Fixed

- 消息事件先交给 Agent、再交给 Raw 处理器，避免任意消息监听提前消费提及、私聊或唤醒词消息；路径命令和文本匹配仍然优先。 ([#378](https://github.com/AlonaBot/AlonaBot/pull/378))
- 全局拒绝的会话不再触发消息匹配、事件路由和 Agent，此前只拦截命令和发送。 ([#401](https://github.com/AlonaBot/AlonaBot/pull/401))
- 上传者可用 `media.Grant` 让另一个插件把媒体发到指定会话，接收方仍须有发送权限；省略会话时只授予读取。 ([#412](https://github.com/AlonaBot/AlonaBot/pull/412))
- 插件的 `OnConfigLoad` 回调 panic 时，SDK 记录原因并拒绝这份配置，插件继续使用原配置，不再整个进程退出。`errcode.Of` 收到以 `error` 返回的空 `*errcode.Error` 时返回 0，不再 panic。 ([#420](https://github.com/AlonaBot/AlonaBot/pull/420))
- 正则路由的回调在延续中同样收到完整匹配和捕获组；延续回调调用 `Wait` 后读取到的配置与等待前一致。 ([#397](https://github.com/AlonaBot/AlonaBot/pull/397))
- 编辑消息在最后一次 Hook 之后核对格式与限额；向其他实例发送不可读的媒体、在出站 Hook 中要求确认会在发出前被拒绝。逐条发送缺少平台明细时，仍返回部分成功、已确认的消息 ID 和原始错误。 ([#386](https://github.com/AlonaBot/AlonaBot/pull/386))
- Adapter 声明无效时，TCP 和 stdio 连接都会在握手阶段报告注册错误及原因；共享扩展的示例在注册时固定，之后修改输入不再影响已注册的示例。 ([#385](https://github.com/AlonaBot/AlonaBot/pull/385), [#388](https://github.com/AlonaBot/AlonaBot/pull/388))
- 回退启动失败但仍启用的组件后，目标版本会直接启动，不再停在未运行状态。 ([#400](https://github.com/AlonaBot/AlonaBot/pull/400))
- Core 在启动清理期间收到停止信号时正常退出，不再以退出码 1 报告状态库事务错误。 ([#374](https://github.com/AlonaBot/AlonaBot/pull/374))
- 正常停止 Core 时，不再为每个在线账号记录一条离线事件投递失败的 ERROR 日志。 ([#429](https://github.com/AlonaBot/AlonaBot/pull/429))

[0.6.0]: https://github.com/AlonaBot/AlonaBot/releases/tag/v0.6.0
