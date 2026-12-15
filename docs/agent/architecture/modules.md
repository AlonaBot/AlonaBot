# 模块与职责

Core 与 SDK 共用 `github.com/AlonaBot/AlonaBot` module。官方组件使用独立仓库与 module；`tests/` 独立运行本仓 Core CLI 的端到端测试。整合发行从官方组件仓库取最新正式资产，并在 `source.json` 记录实际版本。

| 模块（路径） | 负责 | 不负责 |
| --- | --- | --- |
| `contracts/` | `.proto` 源（`proto/`）与生成类型（`pb/alonabotv1`）、manifest/release/消息结构校验、原生消息资源模型与编解码（`message`）、定义 Schema 校验与资源定位（`validate`）、调度触发计算（`schedule`）、通用 Markdown 解析（`markdown`，Goldmark）、兼容 fixture；生成工具 `contracts/internal/protocgen`（只由 go:generate 运行） | 任何运行时 I/O、会话状态、平台/GORM 依赖 |
| `internal/wire/` | 帧编解码（4 MiB 上限）、TCP/stdio 传输、Session 调用表、准入预算、优先通道、取消，以及 Adapter 交付的标准事件类型与载荷匹配 | 业务路由、权限、插件生命周期决策 |
| `internal/tune/` | 调优参数表：名称、缺省值、单位、约束与 `--args` 解析 | 参数的业务含义（由使用方实现） |
| `internal/clock/` | Scheduler 与 continuation 共用的真实时钟、手动时钟及当前时间/定时器/取消语义 | 协议帧的真实绝对期限、其他 Core 子系统的时间 |
| `internal/oslock/` | 跨进程 OS 独占文件锁（flock / LockFileEx），供 core.lock 与 runtime.lock 共用 | 锁的业务语义（何时加锁由调用方决定） |
| `internal/inproc/` | 库模式组件的启动参数和资源绑定；按 SDK 类型取得同进程和独立进程夹具的启动入口 | 启动流程本身（归 SDK 与 `internal/core/runtime`） |
| `internal/logscope/` | 保存当前 goroutine 的日志上下文，嵌套登记结束后恢复外层，共用已绑定调用的日志标记 | 组件身份、调用编号和日志出口由调用方提供 |
| `internal/pluginkit/` | 只读资源检查、构建、组件归档打包；通过临时模块视图选择 SDK 并链接内部资源 | 开发运行编排（归 `internal/development`）、安装与预检（归 `internal/core/packages`） |
| `sdk/internal/registry/` | SDK 运行时登记与状态：按上下文选择组件或独立进程默认 Session，持有激活信息、父调用、日志绑定、翻译目录和 Profile 快照读取入口，执行协议调用与能力检查；准备配置并提供配置视图；共享注册状态、HTTP 路由、Adapter 分派、RPC 流关联和固定服务客户端 | 连接与回调的生命周期、Session 的发布与撤销时机（归根 SDK）；公开 API（归各分类包） |
| `sdk/`（含 `sdk/message`、`sdk/sqlitedb`、`sdk/gormdb`、`sdk/llm`、`sdk/agent` 等子包） | 组件侧 API：根包只放插件对象、按回调分类的 Context/Send、注册 builder、生命周期 Hook 与运行入口，动态任务、类型化 RPC、Event Bus、按钮、媒体、会话历史、工具、平台动作、选项来源、命令目录、包管理与 HTTP 路由按类别放在 `sdk/task`、`sdk/rpc`、`sdk/pubsub`、`sdk/button`、`sdk/media`、`sdk/conversation`、`sdk/tool`、`sdk/action`、`sdk/options`、`sdk/command`、`sdk/packages`、`sdk/web`，Rule、工具可见性判断、权限、事件声明、独立消息操作、翻译、组件目录与 Profile 覆盖分别归 `sdk/rule`、`sdk/visible`、`sdk/permission`、`sdk/event`、`sdk/send`、`sdk/i18n`、`sdk/component`、`sdk/config`；根包负责 Session 生命周期和 runtime.lock；公开消息与事件 API 使用 `sdk/message` 的消息、事件、`SendResult` 与媒体类型，会话字符串、消息句柄与用户字符串是 string，由 `sdk/message` 的 `SID`/`ParseSID`、`Ref`/`ParseRef`、`UID`/`ParseUID` 拼接与拆分，错误使用 `sdk/errcode`；受管 SQLite 的 `database/sql` 与 GORM 两个按需入口；`sdk/llm` 提供 Generate/GenerateStream，`sdk/agent` 提供 Run/RunStream，`sdk/agent/hook` 与 `sdk/agent/goal` 提供 Agent 钩子声明和持久目标契约 | Core 状态库、管理凭证、其他插件 |
| `internal/core/` | 状态库与 core.lock、进程、RPC 编排、路由、权限、媒体、服务、调度、HTTP、配置、管理 | 平台协议细节（交 adapters）、插件进程内逻辑 |
| `internal/core/tracing/`、`internal/core/logging/` | 执行入口登记所属 Core、调用和当前步骤，日志出口恢复关联并统一写入。步骤采集和日志持久化随文件开关启用 | 业务结果由入口从原始返回值读取，组件日志由 SDK 提供调用身份 |
| `internal/core/state/` | 打开与关闭状态库，装配业务 Store 并协调跨包事务，详见[状态归属](state-ownership.md) | 调用方的业务准入和运行时编排 |
| `internal/core/runtime/` | 组件运行槽、操作队列及退出裁决；编排候选、启停、唤醒及 Adapter 实例，向在线 Session 下发配置文件覆盖与日志级别，提供管理和遥测投影 | 进程树监督（归 `supervisor`）、Session 停止协议（归 `host`）、各业务分发表 |
| `internal/core/profile/` | 配置文件快照、指派、覆盖校验和管理写入；读取派发准入、消息过滤、工具策略和平台设置，生成 Bootstrap 覆盖 | Session 通信（归 `runtime`）、派发与唤醒 |
| `internal/app/` | 装配 Core、管理 HTTP 和静态 WebUI，验证运行依赖并将开发描述交给 runtime；维护 Core 的停机结果和进程级重启交接 | 开发构建、SDK 对象绑定、组件运行槽 |
| `internal/development/` | 从工程目录或 SDK 对象准备开发描述及 WebUI 文件系统，复用 pluginkit 检查和构建，编排离线 Session 与热重载 | Core 装配、进程级重启及组件运行槽 |
| `internal/generate/` | 构建期与测试期的扫描器：扫描入口包、检查资源与注册入口，返回结构化绑定，按入口生成经 overlay 链接的只读资源查找代码；CLI 构建与 plugintest 的现场扫描共用 | 运行时资源读取（归 SDK）、写作者目录 |
| `internal/componentresources/` | 按入口选择 CLI 注入资源，或把代码中的 Metadata 与缺省身份装配为启动资源；从文件系统读取工程清单与资源，私有字段保留启动时报告的读取错误；每个 Session 显式绑定 | 工程扫描（归 `internal/generate`）、Assets 释放（归 Core runtime）、公开 Metadata 类型（归 `sdk/component`） |
| `internal/payloadschema/` | 共用源码类型与反射类型的 Service 和工具 JSON Schema 规则、规范化字节及任务参数检查 | 源码登记扫描与 SDK Handler 分派 |
| `internal/console/` | 终端 Adapter、终端识别和输入输出协调，CLI 与 `embedded.New().Run()` 共用 | 通用 Core 装配 |
| `embedded/` | 库模式建造者及 Start、Run、Wait、Handler；从 development 取得 SDK 描述，交由 app 装配 Core | Core 装配和开发 CLI |
| `sdk/adapter` | 冻结平台声明和发送分发；`NewBot` 在宿主进程中管理单个 Adapter 实例、游标文件、事件回调和 HTTP | Core 的插件、策略、媒体存储和命令路由 |
| [alonabot-agent](https://github.com/AlonaBot/alonabot-agent) | 官方 Agent 组件（`role: agent`）：对话循环、Provider、工具与 MCP、记忆、技能、定时任务与 `llm.generate`；只经 SDK 与 Core 通信，可被社区 Agent 替换 | Core 的工具策略、确认与会话存储（归 Core） |
| [alonabot-adapter-telegram](https://github.com/AlonaBot/alonabot-adapter-telegram) | 官方 Telegram Adapter 程序：接收、标准化、发送计划、能力与平台映射 | Core 策略、命令路由、游标持久化与按钮 token（归 Core） |
| [alonabot-adapter-onebot11](https://github.com/AlonaBot/alonabot-adapter-onebot11) | 官方 OneBot 11 Adapter 程序：正向与反向（经 Core 统一端口）WebSocket 连接、接收、标准化、发送计划、能力与平台映射，以及本地模拟服务 | Core 策略、命令路由与按钮 token（归 Core） |
| `plugintest/` | 插件测试套件：从 `plugintest.New(t)` 链式设置后调用 `Start()`，在 `go test` 中启动真实 Core、测试 Adapter 与被测插件，每个 Harness 在自身范围按入口复用扫描结果，将绑定和测试 Adapter 的显式资源交给本次 Core。配置多平台账号与操作结果，按 trace 归属并行事件和媒体取件记录；Connect 经 sdk/debug 连接运行中的 Core | Core 的检查与派发（照常由 Core 执行，不另建路径） |
| `cmd/alonabot/` | Core 启停、开发者与管理 CLI 的装配入口 | 业务逻辑（只组装） |
| `examples/plugins/` | 随 SDK 编译的示例与集成样例 | 生产代码依赖 |
| [alonabot-webui](https://github.com/AlonaBot/alonabot-webui) | 官方 WebUI 组件（`role: webui`，）：Vite + TypeScript + React 19 管理界面及 Go 后台进程；进程与同一份 `dist` 按平台同包发行 | Core 管理数据的所有权与写入规则（经 Admin API 操作） |
| `Dockerfile`、`docker-compose.yml`、`deploy/` | 官方容器镜像、compose 整合包入口与 `install.sh` | Core 行为（镜像与脚本只安装发行归档的内容） |

CLI 根入口和 `run` 共用信号 context，覆盖开发构建、Core 和热重载。`internal/app/start.go` 编排启动阶段，`assembly.go` 装配业务服务，`management.go` 接线管理服务与 HTTP，`settings.go` 发布和重载 Core 设置，`lifecycle.go` 负责运行循环、停机与重启交接。开发 Adapter 先完成 REGISTER，app 再按实际能力检查其余开发组件。热重载产物在独立目录构建，app 在 runtime 队列内核对当前身份和依赖，通过后才换槽。Core 停机停止管理接纳并取消、等待管理任务，排空 Router 和 Hook，再按同一个起点停止各组件。CLI 在 Core.Wait 返回后取消并等待轮询，最后消费 app 的 RestartSpec。

单组件构建选择一个资源入口；库应用合并依赖图中的组件入口。两条路径都替换所选 SDK 的 `internal/componentresources/lookup.go`，作者入口可继续使用 `sdk.Run`、`sdk.RunAdapter` 或 `embedded`。本地 SDK 直接走 overlay，缓存 SDK 在临时模块视图中使用原版本源码的副本。库模式在验证组件身份后传递绑定；插件在运行锁内绑定资源、冻结登记并收集路由，随后进入握手。Adapter 保留 Session 描述的认证诊断路径，正常启动时将相同绑定交给配置对象。

每个 Core 的 runtime 通过 `WakeOptions{Store, Global, QueueRequests, QueueBytes, Start}` 创建唯一的 `supervisor.Waker` 并注入 `supervisor.Spec.Waker`。`EnsureActive(ctx context.Context, pluginID string, payloadBytes int64) (func(), error)` 合并启动、管理三种等待预算并返回活动释放函数；`Ready(running *Running)` 在 ACTIVATED、摘要核对及 Router、Bus、HTTP、Scheduler 全部绑定后开放交付。`AcquireActivity(pluginID string, session *wire.Session) (func(), error)` 只取得当前 Session 引用，幂等释放始终归属原 Session。`Running.StopIdle(t0 time.Time, lastActivityAt time.Time) host.StopResult` 在逐插件锁与 Waker 活动门禁内复核管理状态、Session、Ready、零引用与实际活动结束时刻，变化时返回 Cancelled；进入 QUIESCING 后冻结新派发，新请求等待旧树退出、SUSPENDED 与下一次 Ready。wire 的 `Options.RequestActivity func(*wire.Inbound) (func(), *pb.ErrorInfo)` 经 host.ActivateOptions、supervisor.Prepare 同步接入 Waker，与 Session 在途登记共用临界区；正常 WaitIdle 覆盖整个准入区间。

Router 与 Broker 的 `Options.EnsureActive`、HTTP 的 `Server.SetWake(snapshot, ensure)` 共用同一唤醒入口；匹配、过滤及准入先于唤醒，完整绑定后按原绝对期限复核代次和路由。`router.WithActivity(p, acquire)` 包装实际调用与 EVENT 写出并组合原 `Request.Late`；Hook、已运行 schedule 同样经过该包装。Bus 的 `Attach(p router.Plugin, caller ...router.Caller)` 保留单参数入口，生产装配传订阅者自身 Caller，通过 `Options.AcquireActivity` 持有排队工作。媒体通过 `Store.SetActivity`、延续与等待通过 `continuation.Options.AcquireActivity` 接入；主动出站服务在生产 Handler 中持有至实际业务返回。HTTP 引用在反向代理返回时释放；HTTP/Bus 仍在执行的 SDK 回调沿用正常停止截止。

`Router.Options.MessageConfig` 按会话配置文件读取 Active 配置，并合并 `Resolve` 与有效 `Overrides`。Waker 通过 `Activity(pluginID string) ActivityStatus` 提供 Session、Ready、References、LastActivityAt、ColdStarts 与 ColdStartSequence 的独立快照；Core 空闲控制器消费后经 `AcknowledgeColdStarts(pluginID string, through uint64)` 回收历史前缀，常驻、停用和休眠实例同样消费。控制器按窗口清理记录并保持固定冷却截止。Scheduler 到期唤醒保留原 JOB_TIMEOUT，验证入口见[源码开发](../development/verification.md#验证改动)。

`scheduler.Options.EnsureActive func(ctx context.Context, pluginID string, payloadBytes int64) (release func(), err error)` 由 app 接到同一 `runtime.Runtime.EnsureActive`；`func (s *Scheduler) Suspend(pluginID string)` 保留正常 IDLE 计划。静态绝对期限为原 scheduled_at 加 JOB_TIMEOUT，动态从取得并发名额、开始交付或唤醒等待时计算；等待保留运行槽与动态并发名额，按完整 HandlerRequest 编码字节占用既有唤醒预算。相同代次与路由的 resume Attach 保留计划、已接纳项、已消费 at 的待交付所有权、起点和暂停状态；清理未注册的过期 at 并更新 Expired/Unregistered、归还配额。Supervisor 独占独立进程的调度撤销与 Released，旧树退出只释放旧 Session 的实际槽；runtime 在操作队列内撤销唤醒失败的计划并保留完整错误。

`internal/core/hook.Runner` 拥有 AfterSend 的接纳、批次执行与排空。消息服务在平台操作前通过 `PrepareAfterSend` 固定快照并预留容量，平台完成后异步提交；调用方返回独立于观察执行。批次沿用 Hook 顺序，独享 REQUEST_TIMEOUT；Core 停止时调用 `Close` 排空或取消，归还活动及根调用引用。调优表定义并发和总容量。三个阶段共用执行起点。入站步骤从配置读取开始，随后记录请求准备、实际组件调用与回包校验。入站 Hook 的配置读取失败保留独立步骤，停用的 Hook 跳过执行。

`internal/core/idle/` 提供：`Resolve(s settings.Sleep, m *manifest.Manifest, independent bool, routes []*pb.RouteDescriptor) Policy` 只读判定准入、原因与全路由 warnings；`New(values tune.Values) *Controller` 与 `CanStop(pluginID string, policy Policy, runtime component.RuntimeStatus, activity supervisor.ActivityStatus, now time.Time) bool` 判定实际空闲、最短运行及固定冷却，由 runtime 操作队列每秒检查并调用 StopIdle。管理设置使用 `File.WithPublisher(publish func(change func() error) error) *File` 共享文档、快照与锁，Update/Reload 交给 runtime.Do 串行发布；有效 sleep 变化后，在循环及文件锁、插件锁外等待原代次恢复并聚合错误。

S-06.1 的 `manage.Options.SleepPolicy` 由 app 注入只读策略：复用 `idle.Resolve` 与已提交的身份匹配快照，管理层沿用原依赖方向。六个休眠管理端点共享管理认证和受管设置发布；CLI 经同一 HTTP 管理服务查询/写入。查询不启动组件，缺有效快照时返回实际 412；写入沿既有锁外恢复并完整返回持久化和唤醒错误。

`internal/core/profile` 负责配置文件的存储编排、实例与会话解析、Active schema 覆盖校验及管理方法。`profile.New(ctx, profile.Options{Store, Settings, Schema})` 建立一次操作的快照；管理写入后刷新状态快照，下一次独立操作重新构造。`Resolve(instance, session) Profile` 与 `Overrides(pluginID) map[string]map[string]json.RawMessage` 在内存中读取快照。HTTP 管理调用方串行化写入，并从读取 Active schema 到提交持有相应插件的管理锁。`internal/core/manage` 经 `RegisterPackages(mux *router.Mux)` 登记管理员包查询与安装服务，安装复用管理流程并返回受影响对象；提供管理 API 及经 `RegisterProfiles(mux *router.Mux)` 登记的四个 `core.profile.*` 固定服务，`cmd/alonabot` 通过 `alonabot profile` 调用管理 API。固定服务 list/current 直接读快照，assign 跳过 schema，set 只读取调用插件的 schema；写入沿 catalog → instances → 包锁（仅 set）尝试互斥，占用时立即返回 FAILED_PRECONDITION。

`internal/app` 将 `profile.Reader` 传给 Router、工具目录、归档库与 runtime，分别读取路由配置、工具策略、归档设置和 Bootstrap 覆盖。Router 通过 `Options.Profiles` 解析插件开关、消息配置和命令前缀。`profile.WithView` / `ReadView` 使一次准入与消息过滤共用配置文件选择、开关、Active 与有效覆盖。PreEvent 在媒体准备前检查开关。`router.Invocation.ProfileID` 与 `Root` 随 Handler、Service、Hook、定时任务与延续附件传递；`Begin() func()` 保留和释放根引用，`AfterFinished(func())` 在整条根调用及延续释放后锁外执行，根已结束时立即执行新登记回调，用于 default Pending 的延后 reload。

`adapter/remote` 通过 `remote.Sink` 在实例启动和离线时通知 Router 启停菜单同步。Router 在 `Attach`、`Detach` 时安排菜单刷新，命令策略变化通过 `CommandsChanged` 触发刷新。管理服务直接调用 Router 注入调试事件和执行菜单请求；消息服务通过同一个 Router 记录发送与编辑回执，调度服务通过它核对调用方 Session。

`profile.Service.EffectivePlatform(id string) (prefixes []string, reply settings.Reply, err error)` 按键合并当前 default 与覆盖，保留显式零值。`internal/app` 向 Router 注入 `Options.Prefixes func(context.Context, *pb.Target) ([]string, error)`，派发使用完整 Target，菜单使用实例身份与 chat 选择聊天的配置文件，话题共用 chat 菜单；同时经 `message.Service.SetReply(resolve func(context.Context, *pb.Target) (settings.Reply, error))` 注入回复读取。设置了 `SendRequest.reply_config` 的请求通过 `Invocation.Root` 共享首条回复标记，根结束时清理。Core 在 Hook 前加入请求所需的修饰并复检。Edit 修饰按 Caller Session、完整 Target 与选定物理消息 ID 的已确认片段关联；非空修饰由 `message.Service.OpenReplyStore` 存入独立 `runtime/reply.sqlite`，按需读取，Session 清理删除关联，Core 启动清理旧运行文件，关闭时释放连接。组件 Session 退出时，`runtime.detach` 调用 `message.Service.Release(router.Caller)`，配置读取中的准备及迟到回执随之失效。

会话访问模式和名单由状态库 `profile` 按配置文件保存；准入在一次状态库快照中读指派和访问设置，复用配置文件指派的优先顺序。Router 在事件派发前检查，命令、发信和工具确认复用 Core 策略；全局禁止的现有判断保持不变。

`internal/app` 将当前 `*runtime.Runtime` 注入 `manage.Options.Components`。管理服务直接读取组件状态、声明、Schema 和配置。runtime 将候选操作、管理启停、实例状态与变更、在线通知放入运行队列。`RestartManaged` 在同一次操作内停止旧实例并重新启用组件。`NotifyLogLevel` 向已激活的 Session 发送 `ServiceLogSetLevel` 并校验回包。

`runtime.Runtime.NotifyProfileOverrides` 读取新快照并向当前在线 Session 下发有效覆盖全集，失败关闭原 Session 并返回实际错误；离线插件在下次 Bootstrap 接收。`profile.Reader.BootstrapProfiles` 按候选 Schema 筛选覆盖集合，无 Schema 时写入空对象。`contracts/configschema.Schema.ApplyProfile(raw json.RawMessage, overrides map[string]json.RawMessage) (json.RawMessage, error)` 提供字段路径替换，`sdk/config.Config.WithOverrides(overrides map[string]json.RawMessage) (Config, error)` 建立独立只读视图并保留子路径。SDK 原子发布集合，每次 Context 构造冻结视图，`c.Config()` 返回整个插件的调用配置，`p.Config()` 与 `s.Config()` 保持基础配置。

`plugintest` 通过 `app.Options.Harness` 传入本次启动的 `*inproc.Harness`。app 接入时钟、调度和分发观察，回填调试地址与凭证，并通过 `runtime.Options.Harness` 将同一对象交给 runtime，供开发组件读取测试资源与实例许可。

配置回复示例沿用现有依赖方向：`contracts/configschema` 检查示例、字段引用与翻译的对应关系，并通过 `Schema.ExampleImages()` 返回去重排序的图片路径；`contracts/i18n` 检查通用词典中示例覆盖的结构与文案类型。`internal/pluginkit` 校验两种配置 schema 引用的图片并收集到资源快照，`internal/core/packages` 在安装和更新时复核。`internal/core/manage` 按 Active 代次的已提交 Journal 选包，只通过认证后的 GET/HEAD 提供包中 `plugin_config_schema.json` 引用的图片。

`sdk/kv` 提供基于 Session 的键值存储；`component.DataDir(ctx)` 优先按 `ctx` 选择所属 Session，同进程插件各取自己的目录，独立进程在 `ctx` 未绑定时使用默认 Session。SQLite 驱动随 `sdk/sqlitedb`、`sdk/gormdb` 或 `sdk/kv` 按需链接，SDK 根包不引入驱动。

`internal/core/diagnostics` 负责诊断数据收集、脱敏与 zip 写入。`internal/core/manage` 的诊断端点与 `cmd/alonabot` 的 `diagnose` 共用 `Write(ctx context.Context, w io.Writer, src Source, opts Options) error`。`Running` 复用当前 `state/component.Store` 与 Schema 回调；`Directory` 对已有 `core.lock` 的只读句柄用 `x/sys` 取得与 Core 相同的 flock / LockFileEx 独占锁，用现有 GORM/SQLite 只读查询主库及已有 WAL 的临时副本。诊断包复用 `state/component` 的记录类型、`contracts/configschema` 的迁移与秘密路径及 `internal/core/secret` 的引用格式；认证、HTTP 响应与 CLI 输出替换由各入口负责。

`internal/core/telemetry` 负责后台周期采集 Core 主进程及各独立组件进程树（经 `internal/core/process.SampleTrees` 纯 Go 跨平台采集）的整机归一化 CPU%、常驻内存（RSS）与运行时间，并在内存中维护固定容量环形历史缓冲（零 SQLite 写入开销）。`internal/app` 装配采样器并注入 `manage.Options.Telemetry`，管理 API 经 `GET /api/v2/core/telemetry` 提供只读快照，同时 `GET /api/v2/core` 返回 Core 启动时刻 `started_at`。

组件 changelog由 `internal/pluginkit` 在 `check`、`build`、`pack` 的资源扫描中校验，`pack` 保留文件原文；`internal/core/packages` 在安装包解压后复核。`internal/core/manage` 通过 `GET /api/v2/packages/{id}/changelog` 读取当前安装包，通过 `GET /api/v2/core/changelog` 读取由 `changelog/v<SemVer>/{en,zh-CN}.md` 生成并编入 Core 的 `changelog_core.go`。

`p.Tool(name).Description(text).Handle(fn)` 为根插件或子插件登记独立工具，二者共享短名空间，回调保留子插件配置作用域。`internal/generate` 为工具的具名输入输出类型生成 JSON Schema，工具目录与提供方使用同一份输入 Schema。`sdk/tool.List` 通过 `Info.Effect` 返回声明的副作用类别，Agent 将 MCP 注解换算后的类别交给 `sdk/tool.Authorize`。`internal/core/tool` 合并声明、确认记录与策略覆盖；管理层批量写入时先持有 catalog 锁，再按组件 ID 顺序取锁，与安装替换使用同一锁层级。`Catalog.SetPolicy` 将 `state/policy.Tool` 交给 `state.Store.SetToolPolicy`，在同一事务内核对安装记录并保存或删除覆盖。

工具默认延后可见。登记时在 `Handle` 前调用 `Visible()` 可让模型直接看到完整定义，`Visible(check)` 则按本次调用判断。`tool.List` 先筛选访问范围和生效策略，再按在线提供方批量查询条件工具。判断继承父调用的用户和目标，使用提供方生效的 Profile；判断中调用 `tool.List` 返回 `CALL_CYCLE`。缺少父调用、提供方休眠或判断失败时，该批工具保持延后可见。Agent 读取 `Info.AlwaysVisible` 决定是否直接加载定义。

`Catalog.SetProfile` 从可信父调用取得操作所属配置文件，工具列表、调用、操作策略查询与确认共用策略计算。优先级依次为配置文件的插件开关、非默认配置文件覆盖、全局 `tool_policy` 与声明缺省值。在途工具确认沿用接纳时的策略快照。独立工具通过 Broker 继承父调用权限、Actor、Target、取消与期限，并保留结果与错误。Router 在绑定锁内登记操作同步与确认记录，并一次读取同代次路由与操作供管理查询。工具与 RPC 共用在线及可唤醒路由来源。全局与默认配置文件的工具策略批量写入共用事务、catalog 锁和组件锁顺序。

SDK 的公开 Context 按回调职责暴露方法，共享私有调用状态与有效期。根 SDK 登记与分派 RPC，`sdk/rpc` 声明与调用服务；RPC Handler 返回即撤销父调用绑定。账号事件、任务和订阅使用显式目标；出站 Hook 提供调用信息与 `EditingRef()`；Wait 属于延续。SDK 的文本匹配、Raw 与事件登记在 `Plugin` 或 `SubPlugin` 上，稳定身份可用 `.ID` 指定。`CommandGroup` 通过 `Command`、`Group` 和 `Permission` 组织路径命令，原先在组上登记的其他路由见[迁移说明](../development/upgrade-v0.6.md#命令组)。匹配器的 `Continue()` 返回延续组装器。Hook 在 `Plugin` 和 `SubPlugin` 上按稳定路由 ID 登记。`CommandContext`、`MessageContext`、`RegexContext`、`EventContext`、`ButtonContext`、`AccountContext`、`RuleContext`、`AvailabilityContext`、`VisibilityContext`、`RPCContext`、`AgentHookContext`、`ToolContext`、`TaskContext`、`SubscriptionContext`、`PreEventContext`、`AccountPreEventContext`、`BeforeSendContext`、`AfterSendContext` 和 `ContinuationContext` 均实现 `context.Context`，分类客户端可直接接收 `c`；命令等消息处理回调中的 `c.Reply(text, more...)` 将文本与片段作为一条消息发送。插件测试的 `Result.RequireReply` 检查 Handler 错误与单次发送的文本。

组件用 `owner.HTTP(method, path).Handle(handler)` 声明 HTTP 路由，`PageTitle(title)` 为路由登记页面目录标题。子插件路由沿用根插件的 URL 前缀；Adapter 在每次 Session 启动时通过 `RegisterHTTP(web.Registrar)` 登记路由。公共页面套件及资源列表归 WebUI：WebUI 经现有鉴权代理读取扩展 HTML，在业务脚本前注入自己选择的样式和有序公共脚本，再以 `srcDoc` 放入沙箱 iframe。Core 按当前 WebUI 的静态目录提供任意资源；文件名与资源数量由 WebUI 决定。WebUI 保留 `window.AlonaBot`、公共 CSS 类名、`--ab-*` 令牌及 `alonabot.plugin` 消息契约。装配时以原页面 URL 解析并保留 `<base>`，业务资源按原地址加载，页面从 `document.baseURI` 读取有效地址。沙箱、父桥与全局搜索由 WebUI 负责；扩展保留自身 HTML、业务脚本、样式与数据接口。`examples/plugins/showcase` 演示页面声明与公共 API。

Adapter 账号配置页面以 `RouteDescriptor.page_purpose = "instance_config"` 声明。`host.Prepare` 在提交注册前按安装角色调用 `contracts/validate`，只接纳每个 Adapter 的一条带标题、要求管理会话的 GET 配置页面；`manage` 在组件列表发布 `purpose`。页面跟随组件 Session，账号实例停止时仍可使用。WebUI 经 `config.context` 提供当前表单上下文，接收 `config.complete` 的补丁后沿用现有保存流程（[账号配置页面](https://alonabot.github.io/docs/develop/adapter#账号配置页面)）。

[Agent pages.go](https://github.com/AlonaBot/alonabot-agent/blob/main/internal/agent/pages.go) 经 WebUI 公共页面套件与普通管理 HTTP 路由提供人格、MCP、技能、记忆、用户任务及嵌入资源，接口见 [管理 API](../../reference/management/api.md#管理-api)。人格表 `persona` 与会话目录 `conversation_record` 纳入受管库初始迁移 ID:1，记忆保留 ID:2；正文归 Core，Agent 在追加成功后记录完整会话键，目录清理与追加/reset 复用会话锁。普通与定时轮次读取当前人格提示；技能采用轮次快照；MCP gate 协调状态、重连与停止锁存，Session 结束通知按身份隔离并保留最近工具目录。动态任务通过既有 SDK List/Cancel 管理。

`config.ProfileOverrides(ctx context.Context) (map[string]map[string]json.RawMessage, error)` 从 ctx 所属 Session 的 Plugin 读取当前有效覆盖集合并返回深拷贝，HTTP 与生命周期共用该所有者，同进程多个插件各自隔离；独立进程沿用默认 Session。数据复用 Bootstrap/通知的原子发布，Agent 将其与基础配置、`core.profile.list` 合并计算人格引用。

`sdk.AdapterClient` 由 `CommandContext.Adapter()` / `EventContext.Adapter()` 绑定可信平台身份，复用 `Context.CallAction`、`core.action` 与 `adapter.action`。`ActionRequest.use_default_target` 仅供绑定客户端按已声明 scope 选取父调用默认会话或账号；声明、Schema、实例许可、出站 Hook 禁用与生命周期仍由现有链路执行。`sdk/action.Caller` 同时接受绑定客户端、Context 和后台 Client；Instance 的必需方法保持原有集合。

命令菜单由 `internal/core/router/command_menu*.go` 的实例 worker 串行拥有，负责自动计算、模式切换、手动写入、owner 回收和定向就绪事件。`state/chat` 按 Adapter+account 保存模式、聊天关系和位置，事件游标与关系同事务提交；远端每项成功后立即记账。`remote` 只转发类型化配置和操作，SDK 的实例执行锁跨菜单调用与停止排空，Adapter 只承担平台 Set/Get/Delete。
