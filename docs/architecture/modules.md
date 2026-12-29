# 模块与职责

本页列出各模块的路径、负责与不负责的内容，面向判断一件事归哪个模块的贡献者；多个模块协作完成的流程见本目录的其他页面。
更新时机：新增顶层包或模块职责变化时。

Core 与 SDK 共用 `github.com/AlonaBot/AlonaBot` module。官方组件使用独立仓库与 module；`tests/` 独立运行本仓 Core CLI 的端到端测试。整合发行从官方组件仓库取最新正式资产，并在 `source.json` 记录实际版本。

| 模块（路径） | 负责 | 不负责 |
| --- | --- | --- |
| `contracts/` | `.proto` 源（`proto/`）与生成类型（`pb/alonabotv1`）、manifest/release/消息结构校验、原生消息资源模型与编解码（`message`）、定义 Schema 校验与资源定位（`validate`）、调度触发计算（`schedule`）、通用 Markdown 解析（`markdown`，Goldmark）、兼容 fixture；生成工具 `contracts/internal/protocgen`（只由 go:generate 运行） | 任何运行时 I/O、会话状态、平台/GORM 依赖 |
| `internal/core/permission/` | 按可信身份求值，返回通过、拒绝或等待 HTTP 回调 | 执行组件回调 |
| `sdk/internal/expr/` | 构造权限树，求值用户条件和 HTTP 回调 | 认证管理会话 |
| `internal/shared/wire/` | 帧编解码、TCP/stdio 传输、Session 调用表、准入预算、优先通道、取消，以及 Adapter 交付的标准事件类型与载荷匹配 | 业务路由、权限、插件生命周期决策 |
| `internal/shared/tune/` | 调优参数表：名称、缺省值、单位、约束与 `--args` 解析 | 参数的业务含义（由使用方实现） |
| `internal/shared/clock/` | Scheduler 与 continuation 共用的真实时钟、手动时钟及当前时间/定时器/取消语义 | 协议帧的真实绝对期限、其他 Core 子系统的时间 |
| `internal/shared/oslock/` | 跨进程 OS 独占文件锁（flock / LockFileEx），供 core.lock 与 runtime.lock 共用 | 锁的业务语义（何时加锁由调用方决定） |
| `internal/shared/inproc/` | 库模式组件的启动参数和资源绑定；按 SDK 类型取得同进程和独立进程夹具的启动入口 | 启动流程本身（归 SDK 与 `internal/core/component/slots`） |
| `internal/shared/logscope/` | 保存当前 goroutine 的日志上下文，嵌套登记结束后恢复外层，共用已绑定调用的日志标记 | 组件身份、调用编号和日志出口由调用方提供 |
| `internal/core/build/pluginkit/` | 只读资源检查、构建、组件归档打包；通过临时模块视图选择 SDK 并链接内部资源 | 开发运行编排（归 `internal/cli/development`）、安装与预检（归 `internal/core/packages`） |
| `sdk/internal/registry/` | SDK 运行时登记与状态：按上下文选择组件或独立进程默认 Session，持有激活信息、父调用、日志绑定、翻译目录和 Profile 快照读取入口，执行协议调用与能力检查；准备配置并提供配置视图；共享注册状态、HTTP 路由、Adapter 分派、RPC 流关联和固定服务客户端 | 连接与回调的生命周期、Session 的发布与撤销时机（归根 SDK）；公开 API（归各分类包） |
| `sdk/`（含 `sdk/message`、`sdk/sqlitedb`、`sdk/gormdb`、`sdk/ai`、`sdk/agent` 等子包） | 组件侧 API：根包只放插件对象、按回调分类的 Context/Send、注册 builder、生命周期 Hook 与运行入口，动态任务、类型化 RPC、Event Bus、按钮、媒体、会话历史、工具、平台动作、选项来源、命令目录、包管理与 HTTP 路由按类别放在 `sdk/task`、`sdk/rpc`、`sdk/pubsub`、`sdk/button`、`sdk/media`、`sdk/conversation`、`sdk/tool`、`sdk/action`、`sdk/options`、`sdk/command`、`sdk/packages`、`sdk/web`，Rule、工具可见性判断、权限、事件声明、独立消息操作、翻译、组件目录与 Profile 覆盖分别归 `sdk/rule`、`sdk/visible`、`sdk/permission`、`sdk/event`、`sdk/send`、`sdk/i18n`、`sdk/component`、`sdk/config`；根包负责 Session 生命周期和 runtime.lock；公开消息与事件 API 使用 `sdk/message` 的消息、事件、`SendResult` 与媒体类型，会话字符串、消息句柄与用户字符串是 string，由 `sdk/message` 的 `SID`/`ParseSID`、`Ref`/`ParseRef`、`UID`/`ParseUID` 拼接与拆分，错误使用 `sdk/errcode`；受管 SQLite 的 `database/sql` 与 GORM 两个按需入口；`sdk/ai` 的子包提供文本生成、向量、语音、重排与决策服务，`sdk/agent` 提供 Run/RunStream，`sdk/agent/turn` 管理主动对话，`sdk/command/menu` 管理平台菜单，`sdk/platform` 负责实例发现与调用，`sdk/adapter/format` 声明和编解码扩展格式 | Core 状态库、管理凭证、其他插件 |
| `internal/api/` | `Routes` 组合 HTTP 路由。配置、包和 Profile 各自提供独立的 `HTTPHandler` 与 `RPCHandler`，按入口校验权限并转换请求和响应 | 组件启停、配置提交和进程所有权 |
| `internal/shared/httpapi/`、`internal/shared/debugevent/` | HTTP 路径、实例创建请求与带平台身份的调试回复 | 安装、休眠与更新策略 |
| `internal/shared/concurrent/` | 受锁保护的状态和按键互斥 | 业务决策、进程与会话状态 |
| `internal/core/` | 状态库与 core.lock、进程、RPC 编排、路由、权限、媒体、调度与配置 | 平台协议细节、插件进程内逻辑 |
| `internal/core/component/` | `Installer` 处理安装、更新与回滚，`Lifecycle` 负责启停和卸载，`Inventory` 查询清单，`Sleep` 协调休眠与唤醒 | HTTP 解析、进程树监督 |
| `internal/core/config/apply/` | `Editor` 维护 Pending 与发布操作，按阶段和事件决定转移，按原 Session 或已提交修订恢复 | HTTP 响应、路由注册 |
| `internal/core/build/`、`internal/core/github/`、`internal/core/tasks/` | 分别拥有源码构建和工具链、下载及发行查询、后台任务结果与取消 | 组件代次切换 |
| `internal/core/policy/` | 命令策略、全局拒绝名单与实例许可的判定和写入。`operators` 在同一把锁内更新管理员名单与全局拒绝名单，并把设置文件中的管理员发布到策略 | 请求解析、命令派发（归 `router`） |
| `internal/core/preferences/`、`internal/core/render/` | 分别管理缺省语言、下载来源与 GitHub 设置，以及渲染服务的连接设置、状态检查和试渲染 | 设置文件的读写与校验（归 `settings`）、组件内的渲染请求（归 `sdk/render`） |
| `internal/core/plugindata/` | 在组件锁内按代次读写组件的数据库、KV 与数据文件，生成导出归档 | Core 状态库、数据迁移与代次切换 |
| `internal/core/agenttask/` | 列出和取消在线 Agent 的运行任务，转发工具确认并记录管理操作 | 任务执行（归 Agent）、后台任务（归 `tasks`） |
| `internal/core/usage/` | 按时间和维度汇总模型用量，供管理接口与组件查询共用 | 用量明细的写入和扫描（归 `state`） |
| `internal/core/component/launch/`、`internal/core/component/session/` | 准备清单、资源和 Bootstrap，绑定 Session 分发入口 | 当前运行槽的所有权 |
| `internal/core/tracing/`、`internal/core/logging/` | 执行入口登记所属 Core、调用和当前步骤，日志出口恢复关联并统一写入。步骤采集和日志持久化随文件开关启用 | 业务结果由入口从原始返回值读取，组件日志由 SDK 提供调用身份 |
| `internal/core/diagnostics/` | 诊断数据收集、脱敏与 zip 写入，见[诊断包采集](observability.md#诊断包采集) | 认证、HTTP 响应与 CLI 输出替换（归各入口） |
| `internal/core/telemetry/` | 后台周期采集 Core 与组件进程树的资源用量并保存内存历史，见[资源遥测采集](observability.md#资源遥测采集) | 持久化（不写 SQLite） |
| `internal/core/state/` | 打开与关闭状态库，装配业务 Store 并协调跨包事务，详见[状态归属](state-ownership.md) | 调用方的业务准入和运行时编排 |
| `internal/core/component/slots/` | 组件运行槽、操作队列及退出裁决；编排候选、启停、唤醒及 Adapter 实例，向在线 Session 下发配置文件覆盖与日志级别，提供管理和遥测投影 | 进程树监督（归 `supervisor`）、Session 停止协议（归 `host`）、各业务分发表 |
| `internal/core/profile/` | 配置文件快照、指派、覆盖校验和管理写入；读取派发准入、消息过滤、工具策略和平台设置，生成 Bootstrap 覆盖 | Session 通信（归 `component/slots`）、派发与唤醒 |
| `internal/core/auth/` | 管理员凭据、首次领取、登录会话与页面请求授权 | 业务路由和组件配置 |
| `internal/core/adapter/` | 账号能力、实例登记与事件接纳契约。`remote` 绑定远程 Session，`memory` 提供内存实现 | 事件派发与菜单任务调度（归 `router`） |
| `internal/core/app/` | 装配 Core、插件 RPC、HTTP 和静态 WebUI，验证运行依赖并向运行槽登记开发组件。负责启动失败清理、停机和进程重启交接 | 开发构建、SDK 对象绑定、组件运行槽 |
| `internal/cli/development/` | 从工程目录或 SDK 对象准备开发描述及 WebUI 文件系统，复用 pluginkit 检查和构建，编排离线 Session 与热重载 | Core 装配、进程级重启及组件运行槽 |
| `internal/core/build/generate/` | 构建期与测试期的扫描器：扫描入口包、检查资源与注册入口，返回结构化绑定，按入口生成经 overlay 链接的只读资源查找代码；CLI 构建与 plugintest 的现场扫描共用 | 运行时资源读取（归 SDK）、写作者目录 |
| `internal/shared/componentresources/` | 按入口选择 CLI 注入资源，或把代码中的 Metadata 与缺省身份装配为启动资源；从文件系统读取工程清单与资源，私有字段保留启动时报告的读取错误；每个 Session 显式绑定 | 工程扫描（归 `internal/core/build/generate`）、Assets 释放（归组件运行槽）、公开 Metadata 类型（归 `sdk/component`） |
| `internal/shared/payloadschema/` | 共用源码类型与反射类型的 Service 和工具 JSON Schema 规则、规范化字节及任务参数检查 | 源码登记扫描与 SDK Handler 分派 |
| `internal/cli/console/` | 终端 Adapter、终端识别和输入输出协调，CLI 与 `embedded.New().Run()` 共用 | 通用 Core 装配 |
| `embedded/` | 库模式建造者及 Start、Run、Wait、Handler；从 development 取得 SDK 描述，交由 app 装配 Core | Core 装配和开发 CLI |
| `sdk/adapter` | 冻结平台声明和发送分发；`NewBot` 在宿主进程中管理单个 Adapter 实例、游标文件、事件回调和 HTTP | Core 的插件、策略、媒体存储和命令路由 |
| [alonabot-agent](https://github.com/AlonaBot/alonabot-agent) | 官方 Agent 组件（`role: agent`）：对话循环、Provider、工具与 MCP、记忆、技能、定时任务与 `ai.generate`；只经 SDK 与 Core 通信，可被社区 Agent 替换 | Core 的工具策略、确认与会话存储（归 Core） |
| [alonabot-adapter-telegram](https://github.com/AlonaBot/alonabot-adapter-telegram) | 官方 Telegram Adapter 程序：接收、标准化、发送计划、能力与平台映射 | Core 策略、命令路由、游标持久化与按钮 token（归 Core） |
| [alonabot-adapter-onebot11](https://github.com/AlonaBot/alonabot-adapter-onebot11) | 官方 OneBot 11 Adapter 程序：正向与反向（经 Core 统一端口）WebSocket 连接、接收、标准化、发送计划、能力与平台映射，以及本地模拟服务 | Core 策略、命令路由与按钮 token（归 Core） |
| `plugintest/` | 插件测试套件：从 `plugintest.New(t)` 链式设置后调用 `Start()`，在 `go test` 中启动真实 Core、测试 Adapter 与被测插件，每个 Harness 在自身范围按入口复用扫描结果，将绑定和测试 Adapter 的显式资源交给本次 Core。配置多平台账号与操作结果，按 trace 归属并行事件和媒体取件记录；Connect 经 sdk/debug 连接运行中的 Core | Core 的检查与派发（照常由 Core 执行，不另建路径） |
| `internal/cli/` | 每级命令各占一个目录，`cli.go` 只注册直接子命令。管理客户端负责 HTTP 调用和退出码映射 | Core 业务状态与协议实现 |
| `cmd/alonabot/` | 极薄可执行入口：注入构建版本并转交 `internal/cli` | 命令实现与业务逻辑 |
| `examples/plugins/` | 随 SDK 编译的示例与集成样例 | 生产代码依赖 |
| [alonabot-webui](https://github.com/AlonaBot/alonabot-webui) | 官方 WebUI 组件（`role: webui`，）：Vite + TypeScript + React 19 管理界面及 Go 后台进程；进程与同一份 `dist` 按平台同包发行 | Core 管理数据的所有权与写入规则（经 Admin API 操作） |
| `Dockerfile`、`docker-compose.yml`、`deploy/` | 官方容器镜像、compose 整合包入口与 `install.sh` | Core 行为（镜像与脚本只安装发行归档的内容） |

## Agent Hook 与主动对话

Broker 为每次工具派发创建 `router.ToolCall`。派生调用沿用记录，回执向外层工具汇总。`core.tool.terminate` 只接受这次派发绑定的 `Invocation`，结束请求留在本层，由 Agent 决定是否继续。

根 SDK 登记 Agent 钩子，`sdk/agent/hook` 声明运行、模型请求、一次性响应改写、流式正文改写和工具调用前后阶段，`sdk/agent/hook/compact` 声明压缩阶段。`sdk/agent/turn` 提交和控制轮次，Agent 负责执行和投递；通用增量关联与身份校验归 Core 通信层，当前能力状态见 [Agent API](../reference/agent/README.md)。
