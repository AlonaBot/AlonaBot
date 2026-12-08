# 未发布

### Added

- `adapter.NewBot` 可在 Go 程序中直接启动一个平台账号，支持按 SID 发送、接收事件回调与持久化游标，并可通过 HTTP 发送通知、调用平台动作或接收回调。账号写在代码中时，`Run` 只在配置 `Listen(addr, token)` 后开启 HTTP。
- 插件与 Adapter 可以从普通的 Go 构建启动。可省略组件资源，传入 `component.Metadata`，或用 `component.FromFS` 读取现有工程资源。Core 为声明 Assets 的组件刷新受管资源目录，SDK 和 CLI 共用 Service 与工具的 Schema 推导规则。独立 Bot 根据 Adapter 的账号 Schema 补默认值并校验。见[普通 Go 构建的组件资源](../../docs/agent/development/dev-run.md#普通-go-构建的组件资源)。
- `embedded.New()` 支持链式装配 Core。主程序调用 `Run()`，可选择开启终端对话。已有应用调用 `Start(ctx)` 管理生命周期，通过 `Core.Handler()` 挂载公开组件路由和媒体。原有包级启动函数和选项函数改用建造者方法。

- `GET /api/v2/chats` 的每条会话返回所属平台 `adapter_id`。机器人实例从配置移除后，管理界面仍能识别会话平台。

- Core 将命令、事件、定时和派生调用的 Span 保存到独立追踪库，调高日志级别时仍采集。用新版 SDK 重新构建组件后，回调 goroutine 中的默认 `slog` 和 `log.Print` 日志自动归到当前调用，`embedded.New().Run()` 中的同进程组件也适用。Core 自身的日志自动关联当前步骤，关闭文件时仍显示调用编号。追踪跟随日志文件开关，原始日志与追踪库各用一份 `log.file.max_total`，磁盘保留上限合计两份。见[调用追踪](../../docs/agent/reference/management/logs.md#调用追踪)。
- 管理 API 增加原始日志和 Trace 双视图、前后翻页、步骤定位及断线续传。常规保留清理不会中断实时连接，晚到的日志关联使用原记录 ID 更新。见[追踪查询与实时更新](../../docs/agent/reference/management/logs.md#追踪查询与实时更新)。

- 插件可用 `sdk/render.Image` 把 HTML、Markdown 或模板渲染成图片，再通过 `media.Image` 发送。使用此入口的组件需要配套的 Core v0.6.0 或提供渲染设置服务的开发构建。独立渲染服务的地址和 token 在 Core 设置中集中填写，修改后下一次渲染生效。原先自行管理客户端的插件可改用 SDK 入口，见[渲染图片](../../docs/agent/development/rendering.md)。

- 组件可在 `Plugin.OnActivated` 后同步托管操作，通过 `tool.OperationPolicies` 获取当前会话策略并过滤已拒绝的操作。组件撤回操作后，即使该操作曾被确认，也会从工具策略目录中移除。目录仍保留仅通过确认发现的操作和管理员保存的策略覆盖。命令和工具查询保留休眠声明，工具完成授权与确认后才唤醒。采用新接口的组件须与 Core 一起升级。

- 扩展格式和扩展事件直接携带媒体、引用、按钮与消息链资源，定义 Schema 的 `x-alonabot-resource` 注解供 Core/SDK 共用；类型化扩展沿用原生 JSON，Chain JSON 通过 `type/value` 保留片段身份。发送、编辑和预检统一处理资源，入站及 Hook 按接收 Session 快照逐插件授权，重载后排队事件保留原定义。见[原生扩展资源](../../docs/agent/reference/agent/outbound-messages.md#原生扩展资源)。

- 新增 Adapter 的 `Receipt` 完整物理回执汇总、扩展/事件/动作/权限四类类型化定义及标准事件构造器；`Descriptor.Validate` 在业务准备前汇总声明错误，失败经认证握手后向 Core 回传注册阶段诊断。升级共享定义包可改用 `message.ExtensionFormat`、`event.Event`、`action.Action`、`permission.Platform`，扩展通过 `adapter.Handle` 登记并绑定共享定义；动作调用保留 JSON 原文、类型化结果及安全错误。用法见[类型化定义](../../docs/agent/reference/agent/outbound-messages.md#在共享包定义平台功能)。
- SDK 按 Rule、权限、事件、独立消息操作、翻译、组件目录与 Profile 配置归类到对应子包。新增 `rule.FromAdapters` 与 `rule.FromAdapterIDs` 按任一平台筛选，支持与 `rule.Any` 组合；Handler 方法和独立后台调用保持各自的父调用、取消与部分成功语义。

- 入站引用可携带原消息快照，SDK 事件与 PreEvent 保留正文、来源和时间，Core 校验归属并递归授权媒体，发送时省略快照 ([#351](https://github.com/AlonaBot/AlonaBot/pull/351))。
- 新增管理端点 `GET /api/v2/core/telemetry?window=5m|15m|30m`，提供宿主机摘要、Core 与各组件进程树的实时 CPU%、常驻内存（RSS）、运行时长、按角色汇总及 30 分钟纯内存历史采样；`GET /api/v2/core` 响应补充 `started_at` ([#350](https://github.com/AlonaBot/AlonaBot/pull/350))。
- 新增 Core 生命周期管理与原子自更新端点：`GET /api/v2/core/lifecycle`、`POST /api/v2/core/lifecycle/restart`、`POST /api/v2/core/lifecycle/shutdown`、`GET /api/v2/core/update/status` 与 `POST /api/v2/core/update/apply`，支持运行形态检测、在途任务并发 409 互斥、SHA256 与 `--version` 预检、`.bak` 备份替换及跨平台平滑重启。Windows 自更新在具备中断恢复流程前关闭，请在宿主机更新发行归档 ([#352](https://github.com/AlonaBot/AlonaBot/pull/352))。
- 富消息发送可通过 `send.Options{KeepSegmentIndexes: true}` 要求原始片段回执；任一 BeforeSend 改链时，Core 在平台副作用前明确拒绝，交互和定时发送使用同一保证 ([#351](https://github.com/AlonaBot/AlonaBot/pull/351))。
- 插件可用 `GetMessageFormats` 查询目标的出站格式、平台扩展和组合规则。旧 Adapter 的标准格式保留 `unknown`，已有文本限额继续可读 ([#351](https://github.com/AlonaBot/AlonaBot/pull/351))。
- Adapter 预检保留来源类别并使用 Core 授权后的可信 MIME，全程只读 ([#351](https://github.com/AlonaBot/AlonaBot/pull/351))。
- `sdk/tool.RequireConfirmation` 可在操作策略为 `allow` 时要求可信交互用户确认；`deny` 优先拒绝，原 `Authorize` 和发送入口保持现行策略语义 ([#351](https://github.com/AlonaBot/AlonaBot/pull/351))。

### Fixed

- 正常停止 Core 时，不再为每个在线账号记录一条离线事件投递失败的 ERROR 日志。
- 插件的 `OnConfigLoad` 回调 panic 时，SDK 记录原因并拒绝这份配置，正在运行的插件继续使用原配置。此前整个插件进程会退出。
- `errcode.Of` 收到以 `error` 返回的空 `*errcode.Error` 时返回 0，不再 panic。
- 上传者可用 `media.Grant` 让另一个插件把媒体发到指定会话。接收方仍须有发送权限，省略会话时只授予读取。
- 回退启动失败但仍启用的组件后，目标代次会直接启动，不再停在未运行状态。
- 全局拒绝的会话不再触发消息匹配、事件路由和 Agent。此前只拦截命令和发送。
- 正则路由的回调在独立延续中同样收到完整匹配和捕获组。延续回调调用 `Wait` 后读取到的配置修订与等待前一致。

- 编辑在最后一次 Hook 后核对格式及限额；发送与显式预检共用签发前按钮和 Store 来源快照，跨实例及同身份替换实例的不可读媒体、出站 Hook 中的确认在副作用前拒绝。Hook 等值往返先补齐引用再恢复 Markdown 归属，支持同文片段。回复前缀记账覆盖 Hook 前插文本。
- 独立发送保留缺少物理明细时的 partial、已确认 ID、主 ID 与原错；每次物理发送前尊重取消。冻结阶段汇总无效支持键和空处理器，生产能力、操作目录、菜单配置与直接 RPC 沿用静态实例类型的冻结声明，命令同步与作用域菜单分别准入；旧非泛型 SDK 工程获得明确升级诊断。
- 共享扩展的 `Describe` 在调用时保存示例 JSON 快照与原始编码错误，后续复用输入或修改 `Descriptor` 返回字节保持注册示例不变。
- 无效 Adapter 声明在 TCP 和 stdio 下经现有认证与 `SESSION_ERROR` 保留 REGISTER 阶段及类型化错误码；重复事件按名称、扩展和动作按名称及版本诊断，完整原因留在 Adapter 本地，并在运行锁及业务准备前结束。
- 类型化载荷 Schema 保留具名嵌入的对象层次及实际 JSON 编码；声明校验独立汇总组合与权限引用错误，坏扩展示例只按定义校验。回执按首次出现顺序去重逻辑消息 ID，并在记录时复制输入切片，全部物理操作继续保留。
- Agent 的消息事件在 Raw 处理器之前执行，避免任意消息监听提前消费提及、私聊或唤醒词消息；路径命令和全部五种文本匹配继续优先，Agent 返回停止传播后跳过后续 Raw 与消息事件 ([#378](https://github.com/AlonaBot/AlonaBot/pull/378))。
- Core 在推进接收游标前校验普通入站消息链，并复检 PreEvent 返回的消息结构，防止畸形实体范围进入插件 ([#355](https://github.com/AlonaBot/AlonaBot/pull/355))。
- 平台发送部分失败且回复关联写入同时失败时，调用方收到两个错误原因和已有回执，保留原平台错误码与 trace ([#355](https://github.com/AlonaBot/AlonaBot/pull/355))。
- 取消源码构建或停止 Core 时回收受管 Go 命令及编译后代，确认进程树清空后才释放构建锁和暂存目录 ([#355](https://github.com/AlonaBot/AlonaBot/pull/355))。
- 异步安装／更新任务在失败时保留受影响组件与 warning；`command.GetMenu` 同时返回有效菜单条目与原错误 ([#355](https://github.com/AlonaBot/AlonaBot/pull/355))。
- AI Hook 的空观察者在注册时报告 `handler is nil`，避免执行时才触发空函数 panic ([#355](https://github.com/AlonaBot/AlonaBot/pull/355))。
- `plugintest.Connect` 按实际发送的会话记录 Adapter 身份，跨平台发送时与实例、账号保持一致 ([#355](https://github.com/AlonaBot/AlonaBot/pull/355))。
- 管理与恢复场景可以再次构建当前版本的测试包和 Core；场景或 CI 脚本变动时会实际构建夹具，单独修改官方源清单也会执行初始化检查 ([#355](https://github.com/AlonaBot/AlonaBot/pull/355))。
- 严格原片段回执检查在补齐引用目标后比较 Hook 回传，允许 SDK 等值往返，继续拒绝真实改链 ([#351](https://github.com/AlonaBot/AlonaBot/pull/351))。
- Core 自动添加引用、提及、前缀或封装合并转发后，发送回执保留调用方原始片段下标，避免部分成功时误选补发片段 ([#351](https://github.com/AlonaBot/AlonaBot/pull/351))。
- 出站格式查询按实例的 `message.reference` 能力更新 quote 支持状态 ([#351](https://github.com/AlonaBot/AlonaBot/pull/351))。

### Changed

- **SDK 源码接口变更**。将 `p.Tool(tool.Descriptor{...})` 改为 `p.Tool(name).Description(text).Handle(fn)`，其余元数据改用链式方法设置。将 `p.HTTP(web.Route{...})` 改为 `p.HTTP(method, path).Handle(handler)`，在 `Handle` 前设置认证和页面元数据。将 `plugintest.Start(t, plugintest.Plugin(p), ...)` 改为 `plugintest.New(t).Plugin(p)...Start()`，其余选项使用同名方法。完成迁移后重新构建组件。

- **按钮权限行为变更**。普通按钮和延续按钮省略权限时会继承子插件的缺省权限，因此原来任何人可点的按钮可能只允许有相应权限的用户。需要保留原行为时，在按钮组装器上显式写 `.Permission(permission.Anyone)`。见[子插件的缺省权限](../../docs/agent/development/route-registration.md#子插件的缺省权限)。

- **Admin API 升至主版本 2**（`admin_api_major: 2`）。管理请求改用 `/api/v2/`，登录仍用 `/api/auth/`。配置文件指派、名单和会话目录删除只传 sid，`profile assign` 与 `profile unassign` 的会话参数也只写 sid。调试会话用 `adapter call <操作> --to '<sid>'`，账号操作继续按实例调用。升级后请[通过命令行更新旧 WebUI](../../docs/agent/reference/management/install.md#更新旧-webui)，接口对照见[管理会话迁移](../../docs/agent/reference/management/api.md#管理会话与迁移到-v2)。

- **SDK 源码接口变更**。消息和字节媒体构造函数直接返回具体片段。去掉构造后的类型断言。同一变量需要保存不同片段时，声明为 `message.Segment`。媒体构造出错时返回零值片段，请先检查 `err`。见[出站消息](../../docs/agent/reference/agent/outbound-messages.md)。
- `plugintest.Harness.Event` 从 `event.Definition[T]` 推导载荷类型。保留构造器返回的具体声明并传入 `T`，注入标准消息和按钮点击时分别使用 `Harness.Message` 和 `Harness.Click`。`sdk.Scope` 包含 `HTTP` 和 `ConfigOptions`，实现由 SDK 的插件和子插件提供。见[开发运行](../../docs/agent/development/dev-run.md)和[登记指南](../../docs/agent/development/route-registration.md)。

- **会话格式与 SDK 源码接口变更**。会话改用 `实例:类型:会话ID[#话题]`，消息句柄改用 `sid/消息ID`。将 `Via` 改为会话内的实例，账号动作直接传实例名。Adapter 用 `NewReceipt(sid)` 创建回执，需要实例时从回执的会话解析。Core 事务迁移会话策略，类型未知时告警。组件作者须迁移自有会话键、消息句柄和定时目标，并为旧 `core.chats` 配置提供重选流程。见[会话数据迁移](../../docs/agent/reference/management/api.md#从-v050-升级会话记录)。
- 移除独立出站预检入口。插件直接发送并处理回执与错误，Adapter 在平台投递前仍检查消息组合。
- **发送行为变更**。`Send` 和 `SendTo` 默认直接发送。用 `Reply` 或 `c.Send(content, send.Options{ReplyConfig: true})` 套用管理员回复配置。自动回复和流式回复也使用这份配置。
- 将插件的 `ReadNodes` 改为 `c.GetSegments[message.ForwardSegment]()` 或 `c.GetSegments[message.ReferenceSegment]()`。转发或引用只读到一部分时，返回已读到的内容和错误。将 `DescribeMessage` 改为 `GetMessageFormats(sid)`，省略实例选项。

- **SDK 源码接口变更**。旧根包别名与包装改用对应子包，事件声明直接交给登记方法。修改阶段和 Goal Checker 通过 `AgentHook` 登记时固定允许 `@agent` 并启用受控重入。需要其他 RPC 选项的 Checker 用 `p.RPC(goal.Checker(id))` 并显式设置访问范围与重入。见[登记迁移](../../docs/agent/development/route-registration.md#替换旧根包入口)。

- **SDK 源码接口变更**。按钮、动态任务、订阅、RPC、工具、HTTP、配置选项和 Agent 钩子改在插件或子插件上登记。更新声明函数和操作名称后重新构建组件。旧写法与新写法见[登记迁移](../../docs/agent/development/route-registration.md#迁移分类包的登记入口)。

- **SDK 源码接口变更**。事件和 PreEvent 回调在编译时核对 Context 与载荷。消息过滤改用 `OnMessage().Filter(...)`，账号事件改用 `OnAccount`，按钮点击回调改用 `ButtonContext`。消息删除和按钮点击的 PreEvent 回调只返回错误。移除 `event.Scheduled` 和 `sdk.Scheduled` 订阅声明，任务仍可读取调度载荷。动态操作缺省策略改用 `tool.DefaultAllow` 或 `tool.DefaultConfirm`。见[事件迁移指南](../../docs/agent/development/route-registration.md#事件与入站-hook-迁移)。

- `default` 配置文件与全局工具策略共用覆盖。升级自动迁移存量默认覆盖，同名工具与操作取更严格的策略。命令策略只作用于命令路由。

- **SDK 源码接口变更**。文本匹配和 Raw 回调改用 `*sdk.MessageContext`，正则用 `*sdk.RegexContext` 读取 `Match()`；延续仍用 `*sdk.ContinuationContext`，正则延续可加 `match []string`。这些回调应删去空结构体形参。原来在命令组上登记的非路径路由移到插件或子插件，需要时显式设置权限。Rule 只读，时区选项限 Cron，平台动作使用会话或实例目标。其他 Context、任务和事件载荷迁移见[登记指南](../../docs/agent/development/route-registration.md)。

- **SDK 错误处理迁移**。发送等操作返回的本地消息编码错误现在保留原始原因。将 `err.(*errcode.Error)` 直接断言改为 `errcode.Of(err)` 查询错误码。如需错误详情，声明 `var sdkErr *errcode.Error` 后调用 `errors.As(err, &sdkErr)`。原始原因可通过 `errors.Is` 或 `errors.As` 查询。

- **RPC 源码接口变更**。类型化 RPC 迁入 `sdk/rpc`，原 `sdk/service` 已移除。普通 RPC 用 `p.RPC(method).Handle(fn)` 登记，流式 RPC 用 `p.RPCStream(stream).Handle(fn)` 登记，两者的 Handler 均改用 `*sdk.RPCContext`。完成迁移后，使用配套 SDK 重新构建组件。

- **SDK 源码接口变更**。将 `service.Builder.Tool` 和 `Effect` 声明迁移到 `p.Tool(descriptor).Handle(fn)`，使用接收 `*sdk.ToolContext` 的处理函数。若同一能力也需要提供普通 RPC，另用 `p.RPC(method).Handle(fn)` 登记。工具策略继续使用 `plugin_id/name`。

- **协议升级至 2.0**。从 Core 0.5 升级后，请将使用协议 1 的插件、Adapter、Agent 和带入口进程的 WebUI 更新到配套版本。Core 在确认替换、读取路由快照或启动进程前报告 `FAILED_PRECONDITION`，提示组件支持的版本、Core 主版本及所需更新。受影响的单个组件启动失败时，其他组件和 Core 继续运行。更新保留数据；静态 WebUI 继续按 Admin API 版本检查。见[组件协议与升级](../../docs/agent/reference/management/install.md#组件协议与升级)。
- 不兼容的开发构建会在首次启动、离线测试和热重载之前被拒绝。热重载保留正在运行的开发进程。保留数据重装后，如需外部迁移许可，备份后先执行 `reload --manual-migration-approved`，再启用组件。
- 编辑正文支持单条已声明扩展及可选按钮，沿用一次 Editor 调用、完整回执错误与失败租约回收。

- 共享类型化事件与权限定义迁入 `sdk/event.Event` 与 `sdk/permission.Platform`；共享定义包直接依赖分类 SDK。构造器筛选从注册表读取 ID，实例类型由 Go 推导，异构构造器分别调用 `rule.FromAdapters` 后通过 `rule.Any` 组合。

- **Adapter SDK 源码接口变更**。通过 `Registry[I]` 绑定定义，`Adapter[I].Start` 返回 I，I 可为具体类型或接口。将 `Instance.Send` 迁移到标准 Sender 或 `ChainSender`，将手写预检和动作迁移到 `WithCheck` 和 `HandleAction`，并在 `adapter.HTTPRegistrar` 的启动回调中用 `routes.HTTP(route)` 登记托管路由。SDK 每次启动冻结一个快照，逐段发送自动汇总回执。Core 在签发按钮和创建媒体租约前校验 Hook 改写的最终链。见[注册 Adapter 实现](../../docs/agent/reference/agent/outbound-messages.md#注册-adapter-实现)。
- Core 与 Adapter 需用配套源码构建。通用 Markdown 与回复前缀由 Core 统一渲染；新增可选 `TextSegment.core_markdown` 格式归属，Hook 继续接收渲染后的文本及回复前缀。Core 在消息入口清除外部归属，并在每次 Hook 后从可追溯原文恢复；新增 Markdown 由 Core 渲染，标准操作目录隐藏内部归属字段。

- **SDK 源码接口变更**：`sdk/bus` 与 Core 内部同名包改为 `pubsub`；`sdk.Context` 按命令、事件、Rule、服务、任务、订阅、Hook 和延续拆分。插件需按回调类型更新参数，等待消息改用 `ContinuationContext`；迁移示例见[源码开发](../../docs/agent/development/contexts.md#按回调选择-context)。协议与投递语义保持原样 ([#354](https://github.com/AlonaBot/AlonaBot/pull/354))。
- 支持组件配置按字段热更新或重启，新增独立配置修订、幂等应用与状态核对；保留 Profile 即时覆盖和原始代次回滚 ([#358](https://github.com/AlonaBot/AlonaBot/pull/358))。
- **库模式不兼容变更**：库模式入口从模块根包 `github.com/AlonaBot/AlonaBot` 移到 `github.com/AlonaBot/AlonaBot/embedded`，函数、选项与行为不变。宿主程序将 import 改为 `github.com/AlonaBot/AlonaBot/embedded`，并把 `alonabot.Run`、`alonabot.Start`、`alonabot.Plugin`、`alonabot.DataDir`、`*alonabot.Core` 等引用改为 `embedded.` 前缀；`alonabot build` 改按 main 包是否 import 该包识别库模式应用。`plugintest` 的用法不变 ([#376](https://github.com/AlonaBot/AlonaBot/pull/376))。

### Removed

- 移除 `message.FormatMarkdown`、`message.FormatPlain`、`message.TextFormat` 和 `TextSegment.Format`。原先显式指定普通文本的写法改用 `message.Text("原文")`，通用 Markdown 改用 `message.Markdown("**原文**")`。Telegram MarkdownV2 等平台方言通过对应 Adapter 的 Action 发送。旧原生链 JSON 和二进制 Protobuf 仍可读取，正文保留，旧字段不再影响格式。
- 移除插件和各 Context 的 `ConfigRevision()`。用 `Config()` 读取配置，用 `OnConfigChanged` 响应热更新。移除 `rpc.Descriptor.Encoding`，调用方依据服务 Schema 筛选，按服务声明选择 RPC 编解码器。见[配置变更](../../docs/agent/development/config-changes.md)和[服务发现](../../docs/agent/reference/agent/service-protocol.md#服务发现)。
- 协议移除了 `ServiceSpec.tool` 和 `HEARTBEAT`，并保留原字段与帧的编号和名称。使用未发布开发版本写过该字段的组件如果报告旧快照包含未知字段，可更新或保留数据重装配套版本后启用。
- 脚本中 `enable`、`restart`、`pin` 和 `reload` 去掉 `--yes`。批准外部迁移仍使用 `--manual-migration-approved`。
- 移除 Admin API v1 的 `/core/admins` 管理接口。查询用 `GET /api/v2/admins`，修改用 `POST /api/v2/admins/add` 和 `POST /api/v2/admins/remove`。
