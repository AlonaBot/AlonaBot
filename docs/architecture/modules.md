# 模块与职责

本页列出每个模块负责什么、相关的事归谁，面向判断一处改动该放在哪里的贡献者。
更新时机：新增、改名或删除包，或模块职责变化时。

包之间允许的 import 见[依赖方向](dependencies.md)，多个模块协作的流程见[运行时流程](runtime/README.md)。包内的类型和函数用 `go doc ./internal/core/policy` 这样的命令查看。

## 仓库与程序

Core、SDK 与契约在本仓库的 `github.com/AlonaBot/AlonaBot` module 中。端到端测试和官方组件各有自己的 module。

| 位置 | 负责 |
| --- | --- |
| `cmd/alonabot/` | 可执行入口，注入构建版本后交给 `internal/cli` |
| `internal/cli/` | 命令行，每级命令一个目录。通过管理接口操作运行中的 Core，并映射退出码 |
| `internal/cli/console/` | 终端 Adapter 与终端输入输出，`alonabot run` 和 `embedded` 共用 |
| `internal/cli/development/` | 准备开发组件的描述与构建产物，执行离线检查和热重载 |
| `embedded/` | 库模式的建造者，把 SDK 对象交给 Core 启动 |
| `plugintest/` | 插件测试套件，在 `go test` 中启动真实 Core、测试 Adapter 与被测插件 |
| `examples/` | 随 SDK 编译的示例插件与库模式示例 |
| `tests/` | 独立的 module，运行 Core CLI 的端到端测试 |
| `scripts/` | 发行构建与核对、平台验收、提交消息、注释和文档检查 |
| `Dockerfile`、`docker-compose.yml`、`deploy/` | 容器镜像、整合包入口与安装脚本，只安装发行归档中的内容 |

### 官方组件

官方组件使用独立仓库，经 SDK 与 Core 通信。官方组件和预装组件的完整清单在 [`internal/core/trust`](../../internal/core/trust) 的 `official.yaml` 与 `preinstall.yaml`。

| 仓库 | 负责 | 归 Core |
| --- | --- | --- |
| [alonabot-agent](https://github.com/AlonaBot/alonabot-agent) | 对话循环、模型接入、工具与 MCP、记忆、技能。可以换成其他 Agent | 工具策略、用户确认、会话存储 |
| [alonabot-webui](https://github.com/AlonaBot/alonabot-webui) | 管理界面与它的后台进程 | 管理数据及写入规则 |
| [alonabot-adapter-telegram](https://github.com/AlonaBot/alonabot-adapter-telegram)、[alonabot-adapter-onebot11](https://github.com/AlonaBot/alonabot-adapter-onebot11)、[alonabot-adapter-qq](https://github.com/AlonaBot/alonabot-adapter-qq) | 连接平台，转换收到的事件和要发送的消息 | 权限策略、命令路由、按钮 token |

整合发行从这些仓库取最新的正式资产，实际版本记录在归档的 `source.json` 中，见[发行维护](../development/releasing.md)。

## 契约

`contracts/` 保存 Core 与组件共同遵守的格式。这里只有类型和纯函数，没有 I/O、会话状态和平台代码。

| 包 | 内容 |
| --- | --- |
| `contracts/proto`、`contracts/pb/alonabotv1` | Protobuf 源文件与生成的 Go 类型，由 `contracts/internal/protocgen` 生成 |
| `contracts/validate` | 协议消息的校验、定义 Schema 与资源定位 |
| `contracts/manifest` | `plugin.yaml`、包内声明与组件依赖 |
| `contracts/configschema` | 组件的配置声明、校验与变化分类 |
| `contracts/message` | 消息片段、原生资源，以及它们的编码和解码 |
| `contracts/markdown` | Markdown 到纯文本或富文本实体的转换 |
| `contracts/adapterops` | Adapter 标准操作的目录与载荷 |
| `contracts/command` | 菜单模式等 Core 与 SDK 共用的字符串取值 |
| `contracts/debugapi` | 调试请求与响应 |
| `contracts/execution` | Agent 执行记录与模型用量 |
| `contracts/i18n` | 文案目录与占位符格式化 |
| `contracts/kv` | 受管数据库中的键值表 |
| `contracts/release` | GitHub Release 的版本与资产 |
| `contracts/schedule` | 定时规则与下一次触发时刻 |

## 共享包

`internal/shared/` 保存 Core、SDK 与 CLI 都要用的实现。这些包不做业务决定。

| 包 | 负责 | 由调用方决定 |
| --- | --- | --- |
| `wire` | 帧编解码、TCP 与 stdio 传输、Session 调用表、准入预算、优先通道和取消 | 路由、权限和组件生命周期 |
| `tune` | 调优参数的名称、缺省值、单位、约束和 `--args` 解析 | 参数的业务含义 |
| `clock` | 调度与会话等待使用的真实时钟和手动时钟 | 协议帧的期限仍用真实时间 |
| `oslock` | 跨进程的独占文件锁 | 何时加锁 |
| `concurrent` | 受锁保护的状态与按键互斥 | 锁保护什么 |
| `inproc` | 同进程组件的启动参数、资源绑定和测试 Harness | 启动流程 |
| `componentresources` | 读取组件的清单与资源，并绑定到 Session | 工程扫描归 `internal/core/build/generate` |
| `payloadschema` | 从源码类型或运行时类型推导载荷 Schema | 登记与分派 |
| `configenv` | 展开配置值中的环境变量引用 | 哪些字段允许引用 |
| `logscope` | 把日志关联到当前 goroutine 的调用 | 组件身份、调用编号与日志出口 |
| `httpapi` | 管理 HTTP 路径与请求格式 | 接口的行为 |
| `debugevent` | 调试回复中的平台与账号身份 | 事件派发 |
| `releasenotes` | 变更日志校验与发行说明生成 | 版本选择 |

## SDK

`sdk/` 是组件使用的 API。Core 状态库、管理凭据和其他插件的数据不经过这里。

| 位置 | 负责 |
| --- | --- |
| `sdk` 根包 | 插件对象、各类回调的 Context、声明登记、生命周期 Hook 和运行入口。持有 Session 与 `runtime.lock` |
| `sdk/adapter` | 平台接入接口与发送分发。`NewBot` 在宿主进程中运行单个 Adapter，不启动 Core |
| `sdk/message`、`sdk/errcode` | 公开 API 共用的消息、事件、回执类型和错误码 |
| 其他公开子包 | 每个包提供一类功能，如 `sdk/rpc`、`sdk/media`、`sdk/sqlitedb` |
| `sdk/agent`、`sdk/ai` 及子包 | 调用已安装的 Agent 和模型服务，登记 Agent Hook |
| `sdk/debug` | 连接运行中的 Core，发现和调用平台操作 |
| `sdk/internal/registry` | 保存登记内容与 Session 状态。连接、回调和 Session 发布的时机由根包决定 |
| `sdk/internal/expr` | 构造权限条件并求值用户条件与 HTTP 回调。登录会话的认证归 Core |

每个子包的用途见[依赖方向的 SDK 一节](dependencies.md#sdk)。用法见[组件开发文档](https://alonabot.github.io/docs/tutorial/project)。

## 管理 API

`internal/api/` 校验请求、检查权限并转换响应，业务由对应的 Core 包完成。`Routes` 组合全部 HTTP 路由。

配置、程序包和配置文件还接受插件发起的请求，这三个包各有一个 `HTTPHandler` 和一个 `RPCHandler`。

| 包 | 管理的内容 | 业务所在的 Core 包 |
| --- | --- | --- |
| `access` | 权限策略、管理员名单、全局拒绝名单 | `policy`、`policy/operators` |
| `build` | 源码构建环境 | `build` |
| `changelog` | 发行记录 | `changelog` |
| `chats` | 会话记录 | `chat` |
| `configuration` | 组件配置、秘密与配置选项 | `config/apply`、`options` |
| `data` | 组件的数据库与数据文件 | `plugindata` |
| `debug` | 调试事件与平台调用 | `router` |
| `diagnostics` | 诊断包 | `diagnostics` |
| `instances` | Adapter 实例 | `component/instances` |
| `jobs` | 定时任务 | `scheduler` |
| `live` | 运行中的 Agent 任务与工具确认 | `agenttask`、`tool` |
| `logs` | 日志、调用追踪与执行记录 | `logging/admin`、`tracing` |
| `packages` | 组件的安装、启停、版本与页面 | `component` |
| `preferences` | 语言、下载来源、GitHub 与渲染服务设置 | `preferences`、`render` |
| `profiles` | 配置文件与会话指派 | `profile/edit`、`profile` |
| `system` | Core 状态、存储清理、更新、重启与停机 | `selfupdate`、`lifecycle`、`storage`、`telemetry` |
| `tasks` | 后台任务 | `tasks` |
| `tools` | 工具授权 | `tool`、`tool/policies` |
| `usage` | 模型用量 | `usage` |

## Core

`internal/core/` 保存状态、监督组件进程，并执行路由、权限、调度和配置。平台协议和插件内部逻辑不在这里。下表省略 `internal/core/` 前缀。

### 装配与进程

| 包 | 负责 | 相关职责 |
| --- | --- | --- |
| `app` | 装配 Core、插件 RPC 与 HTTP，处理启动失败、停机和进程重启 | 开发构建归 `internal/cli/development`，运行槽归 `component/slots` |
| `component/slots` | 持有运行槽和操作队列，执行启动、停止、重载和休眠，管理运行中的 Adapter 实例 | 进程归 `supervisor`，Session 停止步骤归 `host` |
| `supervisor` | 启动和停止一个组件的完整流程，记录活动引用 | 候选与恢复归 `journal` |
| `host` | 一个 Session 的握手、准备、激活与停止 | 进程归 `process`，持久状态归 `state` |
| `process` | 启动子进程，回收整棵进程树 | 不是安全沙箱 |
| `component/session` | 装配完成后开放固定服务与 Adapter 私有服务 | 当前运行槽归 `component/slots` |
| `component/launch` | 准备清单、资源与启动参数 | 启动归 `component/slots` |
| `idle` | 判断组件能否休眠、是否空闲够久 | 停止归 `component/slots` |
| `lifecycle` | 让 Core 更新、停机与组件操作互斥 | 操作本身归各业务包 |
| `selfupdate` | 校验并替换 Core 程序 | 重启归 `app` |
| `tasks` | 执行可取消的后台操作并保存结果 | Agent 任务归 `agenttask` |
| `httpproxy` | 把 HTTP 请求代理到当前已激活的组件 | 主机与路径分派归 `webhost` |
| `webhost` | 分派站点、组件与媒体请求，隔离组件响应 | 管理认证归 `auth` |

### 组件安装与版本

| 包 | 负责 | 相关职责 |
| --- | --- | --- |
| `component` | `Installer` 安装、更新与回滚，`Lifecycle` 启停与卸载，`Inventory` 查询，`Sleep` 核对休眠资格并手动休眠或唤醒 | HTTP 解析归管理 API |
| `component/catalog` | 只读查询程序包目录、清单与安装记录 | 写入归 `component` |
| `component/instances` | Adapter 实例的归属、配置和启停 | 运行中的实例归 `component/slots` |
| `packages` | 解压并检查安装包，移入不可变的包目录 | 下载归 `github`，登记归 `component` |
| `github` | 查询与下载 GitHub 发行，协调访问限额 | 安装归 `component` |
| `trust` | 官方组件与预装组件的清单 | 来源信任的登记归 `component` |
| `build` | 从源码构建组件，维护 Go 工具链与缓存 | 代次切换归 `journal` |
| `build/pluginkit` | 创建、检查、构建和打包组件工程 | 开发运行归 `internal/cli/development` |
| `build/generate` | 扫描组件源码，生成构建时链接的资源 | 运行时读取归 SDK，不写入作者的工程目录 |
| `candidate` | 复制受管数据库，准备候选资源 | 提交归 `journal` |
| `journal` | 准备、提交、激活候选代次，失败时恢复 | 运行槽归 `component/slots` |
| `gc` | 回收没有引用的代次、程序包与秘密 | 引用关系由状态库决定 |
| `plugindata` | 读写组件的数据库、KV 与数据文件，生成导出归档 | 数据迁移归组件，代次切换归 `journal` |
| `changelog` | 按语言读取 Core 与组件的发行记录 | 文件校验归 `internal/shared/releasenotes` |

### 消息与调用

| 包 | 负责 | 相关职责 |
| --- | --- | --- |
| `router` | 识别调用身份，匹配路由，派发事件，分流固定服务 | 唤醒组件归 `component/slots` |
| `broker` | 把 Service 与工具调用转发到目标组件 | 工具策略归 `tool` |
| `pubsub` | Event Bus 的发布准入与逐订阅者队列，不持久化 | 离线事件不补发 |
| `hook` | 执行三个阶段的 Hook，阻止 Hook 内再次触发 | Agent Hook 由 Agent 执行 |
| `continuation` | 延续调用与等待用户的下一条消息 | 等待只在内存中 |
| `scheduler` | 保存并触发定时任务 | 触发规则归 `contracts/schedule` |
| `adapter` | 平台实例的接口与登记。`remote` 包装独立进程，`memory` 供测试使用 | 事件派发与菜单归 `router` |
| `message` | 核对发送目标与许可，发送、编辑和撤回消息 | 平台转换归 Adapter |
| `message/summary` | 把消息与事件写成一行摘要 | 显示开关归 `settings` |
| `media` | 媒体对象、授权、发送租约与暂存配额 | 平台取件归 Adapter |
| `buttons` | 签发按钮 token，区分插件动作与 Core 确认 | 点击权限归 `router` |
| `tool` | 工具目录、调用策略与用户确认 | 执行归组件 |
| `tool/policies` | 校验工具授权并整批提交 | 判定归 `tool` |
| `options` | 查询配置选项的来源 | 配置值的保存归 `config` |
| `agenttask` | 查询和取消 Agent 的运行任务，转发工具确认，记录管理操作 | 任务执行归 Agent |
| `conversation` | 按插件保存 Agent 会话条目 | 对话内容与压缩归 Agent |
| `chat` | 查询已观察到的聊天，查询和清理延续对话 | 会话指派归 `profile` |
| `i18n` | Core 发给聊天用户的双语文案 | 组件文案归组件 |

### 身份、策略与设置

| 包 | 负责 | 相关职责 |
| --- | --- | --- |
| `auth` | 管理员凭据、首次领取、登录会话与页面授权 | 接口权限归管理 API |
| `permission` | 按可信身份求值权限条件，结果为通过、拒绝或等待组件回调 | 执行回调归 SDK |
| `policy` | 命令策略、全局拒绝名单与实例许可 | 命令派发归 `router` |
| `policy/operators` | 在同一把锁内更新管理员名单与全局拒绝名单 | 判定归 `policy` |
| `profile` | 配置文件快照、会话指派、组件开关、方案绑定与覆盖 | 通知在线组件归 `component/slots` |
| `profile/edit` | 校验并写入覆盖，发布后重载受影响的组件 | 读取归 `profile` |
| `settings` | 读写与校验 `core_config.json` | 组件配置归 `config` |
| `preferences` | 缺省语言、下载来源与 GitHub 设置 | 文件读写归 `settings` |
| `render` | 渲染服务的连接设置、状态检查与试渲染 | 组件的渲染请求归 `sdk/render` |
| `config` | 组件配置文档与 Pending 编辑 | Schema 校验与生效归 `config/apply` |
| `config/apply` | 配置的草稿、发布与恢复 | 组件内的资源切换归组件 |
| `secret` | 配置中的秘密引用 | 秘密字段由配置 Schema 声明 |

### 状态、日志与诊断

| 包 | 负责 | 相关职责 |
| --- | --- | --- |
| `state` 及子包 | 打开状态库、迁移、组合业务 Store、协调跨表事务，见[状态归属](state-ownership.md) | 业务准入归调用方 |
| `storage` | 按存储桶查询占用和清理，见[存储管理](../reference/management/api.md#存储管理) | `app` 装配回调，`logging`、`tracing` 和 `build` 各自管理文件与写入 |
| `logging` | 汇集 Core 与组件的日志，写入控制台、文件和近期缓冲 | 组件日志的调用身份由 SDK 提供 |
| `logging/admin` | 查询历史日志，保存和同步日志级别 | 写日志归 `logging` |
| `tracing` | 记录调用步骤并单独存库，见[调用追踪](observability.md#调用追踪) | 业务结果由各入口报告 |
| `diagnostics` | 收集诊断数据、脱敏并写出 zip，见[诊断包采集](observability.md#诊断包采集) | 认证与 HTTP 响应归管理 API |
| `telemetry` | 采集进程树的资源用量，见[资源遥测采集](observability.md#资源遥测采集) | 历史只在内存中 |
| `metrics` | 按组件、种类和原因累计计数 | 计数只在内存中 |
| `usage` | 按时间和维度汇总模型用量 | 明细的写入与扫描归 `state` |
| `problem` | 跨业务共用的错误分类 | HTTP 状态码归管理 API |

## Agent 与 Core 的分工

以下几件事由 Agent、SDK 和 Core 共同完成，当前能力见 [Agent API](../reference/agent/README.md)。

- **工具回执**：Broker 为每次工具派发创建一个 `router.ToolCall`。工具内部发起的调用沿用它，嵌套工具的回执同时计入外层工具。
- **结束本轮**：工具可以用 `core.tool.terminate` 请求结束本轮，只对它自己这次调用有效。是否继续由 Agent 决定。
- **Agent Hook**：`sdk/agent/hook` 声明运行、模型请求、响应改写和工具调用各阶段，`sdk/agent/hook/compact` 声明压缩阶段。根包登记这些 Hook，Agent 执行它们。
- **主动对话**：`sdk/agent/turn` 提交和控制轮次，Agent 执行并投递结果。Core 核对调用身份并关联增量消息。
