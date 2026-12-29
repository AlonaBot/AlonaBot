# 依赖方向与检查

本页列出仓库内允许的 import、每条依赖的用途和检查方式，面向新增包、新增跨包 import 或审查依赖改动的贡献者。
更新时机：新增或删除包、包之间的 import 变化，或检查方式变化时。

## 依赖方向

依赖指 Go 源码中的 import，不表示运行时的调用或数据流。每部分代码只能依赖下表列出的内容：

| 代码 | 可以依赖 |
| --- | --- |
| `contracts/` | 只有 `contracts/` 自己 |
| `internal/shared/` | [共享包](#共享包)中写明的包、`contracts/` |
| `sdk/` | `sdk/`、`internal/shared/`、`contracts/` |
| `internal/core/`（`app` 除外） | Core 包、`internal/shared/`、`contracts/` |
| `internal/api/` | Core 包（`app` 与 `state` 除外）、`internal/shared/`、`contracts/` |
| `internal/core/app/` | Core 包、`internal/api/`、`internal/shared/`、`contracts/` |
| `internal/cli/`、`embedded/`、`plugintest/`、`cmd/`、`scripts/`、`examples/` | 见[入口、测试套件与脚本](#入口测试套件与脚本) |
| 官方组件仓库 | 见[组件仓库](#组件仓库) |

- **新增 import 要更新本页。** Core 与 SDK 的每个包在下文各占一行，列出它依赖的包。新增的依赖不在表中时，先说明用途并更新对应的行。
- **标准库和第三方模块不在本页管理。** 第三方模块见[依赖管理](../development/dependency-approval.md)。
- **测试、脚本和 CI 遵守同一方向。** 测试额外允许的依赖见[测试代码](#测试代码)。

### 禁止的依赖

| 代码 | 不能依赖 | 原因 |
| --- | --- | --- |
| `contracts/` | 本仓库的其他目录 | 契约被所有代码使用 |
| `internal/shared/{oslock,tune,clock}` | 本仓库的任何包 | 保持最底层，任何包都能使用 |
| `internal/shared/wire` | `sdk`、`internal/core` | 协议运行时由两侧共用 |
| `internal/core/` | `sdk`、`embedded`、`plugintest`、组件仓库 | Core 不包含组件侧代码 |
| `internal/core/`（`app` 除外） | `internal/api`、`internal/core/app` | HTTP 与装配在最外层 |
| `internal/core/app`、`internal/core/component/slots` | `internal/cli/development`、`internal/core/build/pluginkit` | 启动流程和运行槽不构建组件 |
| `internal/api/` | `internal/core/state` 及其子包、SQLite 驱动 | 读写状态库由 Core 的业务包完成 |
| `internal/api/<业务包>` | 其他业务包 | 各业务入口互相独立，由 `internal/api` 组合 |
| `internal/cli/development` | `internal/core/app`、`embedded` | 开发准备不启动 Core |
| `sdk/` | `internal/core`、`internal/cli`、`embedded`、`plugintest`、组件仓库 | 组件只链接 SDK |
| `sdk/internal/` | `sdk` 根包 | 根包依赖这些内部包 |
| `sdk` 根包 | `sdk/{rule,visible,media,conversation,action,command,packages,sqlitedb,gormdb}` | 这些功能由组件按需导入 |
| 任何运行时代码 | `plugintest`、`examples` | 测试套件与示例不进入产品 |

依赖图不允许有环。

## 共享包

`contracts/` 及其子包可以被本仓库任何代码使用。`internal/shared/` 只供本仓库使用，使用范围如下，表中省略 `internal/shared/` 前缀：

| 共享包 | 使用者 | 用途 |
| --- | --- | --- |
| `wire` | Core、管理 API、SDK、`plugintest` | 协议帧、Session 调用和共用的协议名称 |
| `tune` | Core、管理 API、CLI、SDK、`scripts/dist`、`internal/shared/wire` | 读取调优参数的生效值 |
| `oslock` | Core、SDK | 锁定 `core.lock`、组件的 `runtime.lock` 和独立 Bot 的游标文件 |
| `concurrent` | Core、管理 API | 按键互斥。锁由业务对象持有，互斥的调用方共享同一个实例 |
| `httpapi` | 管理 API、`internal/core/app`、CLI、`sdk/debug` | 共用管理 HTTP 路径和请求格式 |
| `clock` | `internal/core/app`、`internal/core/continuation`、`internal/core/scheduler`、`plugintest` | 调度与会话等待共用一个时钟。生产环境装配真实时钟，测试装配手动时钟 |
| `componentresources` | `internal/cli/development`、`internal/core/build/generate`、`internal/core/build/pluginkit`、`internal/core/component`、`internal/core/component/launch`、`internal/core/component/slots`、`internal/shared/inproc`、`plugintest`、`sdk`、`sdk/adapter`、`sdk/component`、`sdk/internal/adapterruntime` | 扫描、构建与启动共用资源清单校验和本次组件的资源绑定 |
| `configenv` | `internal/core/component/instances`、`internal/core/preferences`、`internal/core/render`、`internal/core/settings`、`sdk/adapter` | 共用配置值中的环境变量引用语法、字段声明和列表规则 |
| `debugevent` | `internal/core/router`、`sdk/debug` | 调试回复保留平台与账号身份，SDK 用它还原消息 |
| `inproc` | `internal/cli/development`、`internal/core/app`、`internal/core/component/launch`、`internal/core/component/slots`、`internal/core/logging`、`plugintest`、`sdk`、`sdk/adapter`、`sdk/internal/adapterruntime`、`sdk/internal/session` | 传递同进程组件的启动参数、日志出口和测试 Harness |
| `logscope` | `internal/core/component/slots`、`internal/core/logging`、`internal/core/profile/edit`、`internal/core/router`、`internal/core/tracing`、`sdk/internal/registry`、`sdk/internal/session` | 把日志关联到当前调用，只能在 depguard 列出的文件中使用 |
| `payloadschema` | `internal/core/build/generate`、`sdk/internal/registry` | 源码扫描与 SDK 运行时用同一套规则推导载荷 Schema |
| `releasenotes` | `internal/core/build/pluginkit`、`internal/core/packages`、`scripts/dist`、`scripts/release-notes` | 打包、安装预检与发行共用变更日志校验 |

共享包之间只有两条依赖：`inproc` 依赖 `componentresources`，`wire` 依赖 `tune`。

## Core

每个包占一行，表中省略 `internal/core/` 前缀。以下依赖不逐行列出：

- 所有 Core 包都可以使用 `problem`（错误分类）、`state/component`（组件表）和 `state/database`（状态库的共用错误与事务）。
- 只使用组件表的包直接接收 `*component.Store`，由装配传入 `store.Component`。需要多个业务表的包才接收 `*state.Store`。
- 下列包不依赖上述三个包以外的 Core 包，因此没有单独的行：`adapter`、`component/session`、`config`、`host`、`i18n`、`lifecycle`、`logging`、`message/summary`、`metrics`、`packages`、`permission`、`problem`、`process`、`secret`、`storage`、`tasks`、`trust`。

### 状态库

| 包 | 依赖 | 用途 |
| --- | --- | --- |
| `state` | `state` 的全部子包 | 打开状态库、执行迁移并组合各业务 Store |
| `state/{admin,button,chat,component,conversation,policy,profile,schedule}` | `state/database` | 各自读写一类业务表，彼此不导入 |
| `state/migration` | `state/database` | 复用事务，自带历史表模型，不导入业务子包 |
| `state/database` | `logging` | 用 CRITICAL 级别记录状态库故障，不导入业务子包 |

### 身份、策略与设置

| 包 | 依赖 | 用途 |
| --- | --- | --- |
| `auth` | `state/admin` | 读写管理员凭据与登录会话 |
| `policy` | `component/catalog`、`permission`、`profile`、`router`、`settings`、`state`、`state/policy` | 判定命令策略与实例许可，写入前在组件锁内核对安装记录 |
| `policy/operators` | `policy`、`settings` | 在同一把锁内更新管理员名单与全局拒绝名单 |
| `profile` | `settings`、`state`、`state/chat`、`state/profile` | 建立配置文件快照，通过回调读取组件 Schema |
| `profile/edit` | `auth`、`config`、`config/apply`、`profile`、`router`、`settings`、`state`、`tool` | 校验并写入覆盖，发布后重载受影响的组件 |
| `settings` | `logging` | 用 CRITICAL 级别记录设置文件故障 |
| `preferences` | `config/apply`、`github`、`policy/operators`、`settings` | 修改缺省语言、下载来源与 GitHub 设置 |
| `render` | `config/apply`、`diagnostics`、`settings` | 修改渲染服务设置，输出前遮盖凭据 |
| `config/apply` | `component/catalog`、`config`、`diagnostics`、`host`、`lifecycle`、`packages`、`router`、`secret`、`state` | 编辑、发布和恢复组件配置，更新时核对原 Session |

### 消息、调用与调度

| 包 | 依赖 | 用途 |
| --- | --- | --- |
| `router` | `adapter`、`component/session`、`host`、`i18n`、`logging`、`message/summary`、`metrics`、`permission`、`profile`、`state`、`state/chat`、`tracing` | 识别调用身份，按账号取用实例，派发事件并记录步骤 |
| `broker` | `metrics`、`permission`、`router` | 转发 Service 与工具调用，共用权限匹配并按原因计数 |
| `pubsub` | `metrics`、`router` | 发布事件并按原因计数 |
| `hook` | `adapter`、`router`、`tracing` | 按顺序执行三个阶段的 Hook |
| `continuation` | `adapter`、`router`、`tracing` | 登记延续调用与消息等待，报告等待阶段 |
| `scheduler` | `router`、`state`、`state/schedule`、`tracing` | 保存并触发定时任务 |
| `buttons` | `router`、`state/button` | 签发按钮 token。`message` 与 `router` 通过注入的函数使用它 |
| `message` | `adapter`、`policy`、`router`、`settings` | 核对发送目标与许可，向实例发送和编辑消息 |
| `media` | `adapter`、`router` | 保存媒体并准备发送租约 |
| `conversation` | `router`、`state/conversation` | 保存 Agent 会话条目 |
| `chat` | `component/catalog`、`conversation`、`options`、`state`、`state/chat` | 查询聊天目录并清理延续对话 |
| `tool` | `adapter`、`buttons`、`diagnostics`、`i18n`、`permission`、`profile`、`router`、`state`、`state/policy`、`tracing` | 合并工具目录，核对策略并处理用户确认 |
| `tool/policies` | `component/catalog`、`profile`、`state`、`state/policy`、`tool` | 校验并提交整批工具授权 |
| `options` | `broker`、`router`、`state/chat` | 查询配置选项的来源 |
| `agenttask` | `diagnostics`、`router`、`settings`、`tool` | 查询和取消 Agent 任务，转发工具确认，输出前遮盖凭据 |
| `adapter/memory` | `adapter` | 供测试使用的内存实例 |
| `adapter/remote` | `adapter`、`component/session`、`host`、`logging`、`message/summary`、`state/chat`、`tracing` | 把远程 Session 包装为平台实例，记录账号身份与连接状态 |

### 组件安装与运行

| 包 | 依赖 | 用途 |
| --- | --- | --- |
| `build` | `build/generate`、`build/pluginkit`、`github`、`lifecycle`、`packages`、`settings` | 从源码构建组件，与开发 CLI 共用打包步骤 |
| `build/generate` | `process` | 执行 go 命令，取消时回收整棵进程树 |
| `build/pluginkit` | `build/generate`、`packages` | 检查、构建和打包组件工程 |
| `github` | `diagnostics`、`settings` | 查询与下载发行，返回错误前遮盖凭据 |
| `candidate` | `config`、`secret` | 准备候选数据库，定义数据库路径 |
| `journal` | `candidate`、`config`、`logging`、`packages`、`process`、`secret`、`settings`、`supervisor` | 准备、提交和恢复候选代次 |
| `component` | `adapter`、`build`、`candidate`、`component/catalog`、`config`、`github`、`idle`、`lifecycle`、`packages`、`settings`、`state`、`trust` | 安装、更新、启停和卸载组件，查询页面与休眠资格 |
| `component/catalog` | `candidate`、`packages` | 查询程序包目录、清单与安装记录 |
| `component/instances` | `adapter`、`component`、`config`、`config/apply`、`settings`、`state` | 管理 Adapter 实例的归属、配置和启停 |
| `component/launch` | `host`、`packages` | 准备组件的清单、资源和启动参数 |
| `component/slots` | `adapter`、`adapter/remote`、`component/launch`、`component/session`、`config`、`host`、`httpproxy`、`idle`、`journal`、`logging`、`media`、`options`、`packages`、`process`、`profile`、`pubsub`、`router`、`scheduler`、`secret`、`settings`、`state`、`supervisor`、`telemetry` | 持有运行槽，执行启动、停止、重载和休眠 |
| `supervisor` | `candidate`、`host`、`httpproxy`、`process`、`router`、`scheduler`、`secret` | 启动和停止一个组件进程，记录活动引用 |
| `idle` | `settings`、`supervisor` | 判断组件能否休眠 |
| `gc` | `candidate`、`config`、`packages`、`secret`、`state` | 回收没有引用的代次、程序包与秘密 |
| `selfupdate` | `component`、`component/catalog`、`github`、`lifecycle`、`packages` | 更新 Core 程序，向 `lifecycle` 发布更新状态 |
| `changelog` | `component/catalog` | 读取 Core 与组件的发行记录 |
| `plugindata` | `component/catalog`、`state` | 读写组件的数据库、KV 与数据文件 |
| `httpproxy` | `auth`、`permission` | 代理组件的 HTTP 请求并核对页面授权 |
| `webhost` | `httpproxy` | 按路径分派站点、组件与媒体请求 |

### 日志与诊断

| 包 | 依赖 | 用途 |
| --- | --- | --- |
| `logging/admin` | `logging`、`settings` | 查询历史日志并保存日志级别 |
| `tracing` | `logging` | 读取日志位置，在索引写入协程中切换并清理日志分卷 |
| `diagnostics` | `logging`、`secret`、`settings`、`state/migration` | 收集日志、设置和组件环境，写入前遮盖凭据 |
| `telemetry` | `process` | 采集组件进程树的资源用量 |
| `usage` | `state` | 汇总模型用量 |

### 需要注意的依赖

- **配置文件读取**：`app` 把同一个 `profile.Reader` 交给 `router`、`component/slots` 和 `tool`，三处用相同的规则解析配置文件、开关与覆盖。快照的有效范围见[配置文件解析](runtime/profile-resolution.md)。
- **权限匹配**：`router`、`broker`、`policy`、`tool` 和 `httpproxy` 都用 `permission` 求值，检查顺序和拒绝结果由各自决定。
- **程序包目录**：版本目录的名称只由 `packages.DirectoryName` 生成，安装、启动、回退和回收都使用它。
- **数据文件位置**：数据库路径由 `candidate` 定义，配置快照的文件名由 `config` 定义。
- **私有服务清单**：Adapter 的私有服务名只在 `component/session` 中定义，注册方和 `router` 都从这里读取。

## 管理 API

`internal/api` 的业务包可以使用 `internal/api/internal/{request,response}`，以及除 `app` 和 `state` 以外的 Core 包。`internal/api/system` 使用 `storage` 查询与清理存储桶，`internal/api/internal/response` 使用 `storage.ClearResult` 返回部分清理结果。以下三个包限制了使用位置：

| Core 包 | 使用者 | 用途 |
| --- | --- | --- |
| `tracing` | `internal/api/{debug,logs}` | 为调试调用生成调用标识，查询调用追踪 |
| `auth` | `internal/api`、`internal/api/{configuration,packages}` | 登录与管理会话、页面请求授权 |
| `webhost` | `internal/api/packages` | 组件页面使用同一份沙箱 CSP |

## SDK

每个包占一行，表中省略 `sdk/` 前缀，`sdk` 表示根包。所有 SDK 包都可以使用 `errcode`、`contracts/` 和[共享包](#共享包)，不逐行列出。

`errcode`、`message`、`options`、`internal/dbhook`、`internal/declaration`、`internal/expr`、`internal/mediareader`、`internal/messagecodec` 和 `internal/platform` 不依赖 `errcode` 以外的 SDK 包，因此没有单独的行。

### 入口与运行时

| 包 | 依赖 | 用途 |
| --- | --- | --- |
| `sdk` | `agent/hook`、`agent/hook/compact`、`button`、`component`、`config`、`event`、`internal/adapterruntime`、`internal/cmdargs`、`internal/convert`、`internal/dbhook`、`internal/declaration`、`internal/expr`、`internal/platformclient`、`internal/registry`、`internal/rules`、`internal/session`、`message`、`options`、`permission`、`permission/caller`、`platform`、`pubsub`、`rpc`、`send`、`task`、`tool`、`web` | 登记插件声明，管理 Session 的生命周期 |
| `adapter` | `adapter/format`、`command/menu`、`component`、`config`、`event`、`internal/adapteremit`、`internal/adapterhost`、`internal/adapterhttp`、`internal/convert`、`internal/mediareader`、`internal/registry`、`message`、`permission`、`sdk`、`web` | 登记平台能力，托管实例与独立 Bot 共用同一套接口 |
| `adapter/format` | `internal/convert`、`internal/messagecodec`、`internal/platform`、`message` | 声明平台扩展消息片段 |
| `debug` | `internal/convert`、`message` | 连接运行中的 Core，调用管理接口 |

### 功能分类包

| 包 | 依赖 | 用途 |
| --- | --- | --- |
| `action` | `adapter`、`internal/convert`、`internal/platform`、`internal/registry`、`message`、`permission`、`tool` | 声明和调用平台动作 |
| `button` | `internal/declaration`、`internal/messagecodec`、`message` | 声明按钮动作 |
| `command` | `internal/registry` | 查询命令目录 |
| `command/menu` | `internal/adapterhost`、`internal/convert`、`internal/registry` | 管理平台菜单 |
| `component` | `internal/registry` | 读取组件目录 |
| `config` | `internal/registry` | 读取组件配置 |
| `conversation` | `internal/registry` | 读写会话历史 |
| `event` | `internal/convert`、`message` | 声明标准事件与扩展事件 |
| `gormdb` | `internal/dbhook`、`internal/registry`、`sdk`、`sqlitedb` | 通过 GORM 使用受管数据库 |
| `i18n` | `internal/registry` | 读取翻译目录 |
| `kv` | `sqlitedb` | 复用受管数据库保存键值 |
| `media` | `internal/convert`、`internal/mediareader`、`internal/registry`、`message` | 上传、读取和授权媒体 |
| `packages` | `internal/registry` | 查询、安装和更新组件 |
| `permission` | `internal/expr` | 声明用户权限 |
| `permission/caller` | `internal/expr` | 声明 RPC 与工具权限 |
| `permission/request` | `internal/expr` | 声明 HTTP 权限 |
| `platform` | `internal/adapterhost`、`internal/convert`、`internal/platformclient`、`internal/registry`、`message`、`permission`、`tool` | 选择实例并调用平台动作 |
| `pubsub` | `internal/declaration`、`internal/registry` | 发布和订阅事件 |
| `render` | `internal/registry` | 读取渲染设置并请求渲染 |
| `rpc` | `internal/declaration`、`internal/registry` | 声明和调用 Service |
| `rule` | `event`、`internal/rules`、`sdk` | 组合 Handler 条件 |
| `send` | `internal/registry`、`message` | 在回调之外发送和管理消息 |
| `sqlitedb` | `internal/dbhook`、`sdk` | 通过 `database/sql` 使用受管数据库 |
| `task` | `internal/declaration`、`internal/registry` | 管理定时任务 |
| `tool` | `internal/convert`、`internal/registry`、`message` | 声明和调用工具，返回调用期间的发送回执 |
| `visible` | `internal/rules`、`permission`、`sdk` | 组合工具可见性条件 |
| `web` | `internal/expr`、`internal/registry`、`permission/request` | 声明 HTTP 路由 |

### Agent 与模型

| 包 | 依赖 | 用途 |
| --- | --- | --- |
| `agent` | `ai`、`ai/llm`、`media`、`rpc` | 启动 Agent 运行 |
| `agent/hook` | `agent`、`ai/llm` | 声明 Agent 运行阶段的载荷与补丁 |
| `agent/hook/compact` | `agent/hook` | 声明上下文压缩阶段的载荷与补丁 |
| `agent/turn` | `agent`、`ai`、`media`、`message`、`rpc` | 提交和控制主动对话 |
| `ai/llm` | `ai`、`media`、`rpc` | 文本生成 |
| `ai/embed` | `ai`、`rpc` | 文本向量 |
| `ai/speech` | `ai`、`media`、`rpc` | 语音识别与合成 |
| `ai/rerank` | `ai`、`rpc` | 文档重排 |
| `ai/decide` | `ai`、`rpc` | 结构化判断 |

### 内部包

| 包 | 依赖 | 用途 |
| --- | --- | --- |
| `internal/adapteremit` | `message` | 把平台事件绑定到实例 |
| `internal/adapterhost` | `config`、`internal/adapteremit`、`internal/convert`、`message` | 定义宿主与 `sdk/adapter` 共用的实例接口 |
| `internal/adapterhttp` | `internal/registry`、`web` | 收集 Adapter 的 HTTP 路由 |
| `internal/adapterruntime` | `config`、`internal/adapteremit`、`internal/adapterhost`、`internal/adapterhttp`、`internal/convert`、`internal/registry`、`internal/session`、`message` | 在 Session 中运行 Adapter 实例 |
| `internal/cmdargs` | `message` | 从 Handler 签名生成命令参数 |
| `internal/convert` | `internal/expr`、`internal/messagecodec`、`message`、`permission` | 在 SDK 类型与协议类型之间转换 |
| `internal/platformclient` | `internal/registry` | 让平台调用随回调结束 |
| `internal/registry` | `internal/convert`、`internal/expr`、`message`、`permission/request` | 保存组件的登记内容与 Session 状态 |
| `internal/rules` | `message`、`permission` | 供 `rule` 与 `visible` 共用的条件逻辑 |
| `internal/session` | `internal/dbhook`、`internal/registry` | 管理连接、握手、运行锁和 HTTP 监听 |

### 需要注意的依赖

- **分类包不导入根包。** 分类包定义声明、载荷和调用方法，根包按声明登记 Handler 并构造 Context。例外是 `adapter`、`gormdb`、`rule`、`sqlitedb` 和 `visible`，它们使用根包的类型，根包不导入它们。
- **当前 Session 只从 `internal/registry` 取得。** 根包在读循环开始前发布 Session，关闭时撤销。分类包由此读取就绪状态、父调用、翻译、配置和 Profile 覆盖。
- **类型转换集中在 `internal/convert`。** 公开 API 只出现 SDK 类型，协议类型不外露。

## 入口、测试套件与脚本

| 代码 | 依赖 | 用途 |
| --- | --- | --- |
| `internal/core/app` | 任意 Core 包、`internal/api/...` | 装配 Core、插件 RPC 与 HTTP |
| `cmd/alonabot` | `internal/cli` | 注入构建版本并启动命令 |
| `internal/cli/...` | Core 包、`internal/shared/{httpapi,tune}`、`sdk/{debug,message}`、`contracts/` | 执行命令、调用管理接口、在 Core 停止时管理凭据 |
| `internal/cli/console` | `internal/cli/development`、`internal/core/{app,logging,settings}`、`sdk/{adapter,errcode,message}` | 提供终端 Adapter |
| `internal/cli/development` | `internal/core/{host,logging,packages,state,supervisor}`、`internal/core/build/{generate,pluginkit}`、`internal/core/component/launch`、`internal/shared/{componentresources,inproc,tune}`、`sdk`、`sdk/adapter`、`contracts/` | 准备开发组件、离线检查与热重载 |
| `embedded` | `internal/cli/{console,development}`、`internal/core/{app,settings}`、`internal/core/component/launch`、`sdk`、`sdk/adapter`、`contracts/` | 在库模式中启动 Core |
| `plugintest` | `internal/cli/development`、`internal/core/app`、`internal/core/build/generate`、`internal/core/component/launch`、`internal/shared/{clock,componentresources,inproc,wire}`、`sdk/...`、`contracts/` | 在 `go test` 中启动真实 Core |
| `examples/plugins/...` | `sdk/...` | 示例只使用公共 SDK |
| `examples/devbot` | `embedded`、`sdk/...` | 库模式示例 |
| `scripts/dist` | `internal/core/{packages,trust}`、`internal/shared/{releasenotes,tune}`、`contracts/release` | 发行构建复用安装预检与预装清单 |
| `scripts/release-check` | `internal/core/{packages,trust}`、`contracts/{manifest,release}` | 核对发行包内的组件与来源 |
| `scripts/release-notes` | `internal/shared/releasenotes` | 生成发行说明 |

## 测试代码

测试遵守被测代码的依赖方向，另外允许以下依赖：

| 测试 | 额外依赖 | 用途 |
| --- | --- | --- |
| `internal/core/...`、`internal/api/...` | 任意 Core 包（含 `state`） | 打开真实状态库 |
| `internal/core/adapter/remote` | `sdk/...`、`internal/api/debug`、`internal/shared/inproc` | 启动 SDK 协议夹具，走完整的认证流程 |
| `internal/api/packages` | `internal/api` | 检查组合后的路由 |
| `internal/api/tools` | `internal/api/{access,profiles}` | 检查几个入口共同修改策略的结果 |
| `embedded` | `internal/core/build/{generate,pluginkit}` | 构建测试组件 |
| `plugintest` | `sdk/...` | 编写被测插件 |
| `examples/plugins/...` | `plugintest` | 测试示例插件 |
| `tests/e2e` | Core 包（`app` 除外）、`internal/shared/{componentresources,oslock,tune}`、`sdk/{errcode,message}`、`contracts/` | 构造和核对 CLI 端到端测试的数据 |
| `scripts/dist` | `contracts/validate` | 夹具声明协议版本 |

本仓库的测试不导入、下载、构建或启动 Agent、WebUI、平台 Adapter 与业务插件。这些组件的业务测试在各自仓库中，本仓库用示例或最小的协议夹具验证 Core、SDK 与协议。整合发行会收录正式组件，对它们的静态核对由发行构建与检查工具完成。

## 组件仓库

官方组件使用独立仓库，与本仓库的依赖如下：

| 代码 | 可以依赖 |
| --- | --- |
| 组件的运行代码 | 本仓库的 `sdk/` 与 `contracts/` |
| `alonabot-agent` 的命令入口 | 另可使用 `embedded`，在终端中运行 Agent |
| 组件的测试 | 另可使用 `plugintest` 与 `embedded` |
| 需要平台专有功能的插件与 Agent | 另可使用 Adapter 仓库的公开包：`action`、`event`、`message`、`perm` |

- Adapter 的公开包只依赖 `sdk/`、`contracts/` 和本仓库内不含运行流程的辅助包，导入它们不会带入 Adapter 的运行代码。
- 插件之间、插件与 Agent 之间不互相导入，经 Service、事件或工具协作。
- 模型与 MCP 的 SDK 只由 Agent 使用，见[依赖管理](../development/dependency-approval.md)。
- WebUI 的后台进程只读写自己的数据库。Core 的管理数据由浏览器经管理 API 操作。

## 检查

| 规则 | 由谁检查 |
| --- | --- |
| 不允许循环依赖 | Go 编译器 |
| `internal/api` 不导入 `state` 与 SQLite 驱动；Core 中只有 `app/{api,assembly,http}.go` 可以导入 `internal/api` | [`TestAPILayerBoundaries`](../../internal/api/layer_guard_test.go) |
| `internal/core/tracing` 与 `internal/shared/logscope` 只在登记的文件中使用 | [`.golangci.yml`](../../.golangci.yml) 的 depguard |
| 其余依赖 | 审查时对照本页 |

查看一个包实际导入的本仓库包：

```fish
go list -f '{{join .Imports "\n"}}' ./internal/core/router | grep AlonaBot
```

Core 可执行文件与 SDK 能链接哪些第三方模块，见[链接范围](../development/dependency-approval.md#链接范围)。
