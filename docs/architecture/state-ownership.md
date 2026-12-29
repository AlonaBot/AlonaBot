# 状态归属

本页列出每一类状态存在哪里、由谁写入，以及跨表事务和配置发布的步骤，面向修改状态库、数据目录或配置发布的贡献者。
更新时机：新增或移动一类状态、写入方变化，或配置发布的步骤变化时。

每张数据表的用途见[数据库表结构](database-schema.md)，读写写法见[状态库规范](../standards/state-store.md)。

## 状态归属

每一类状态只有一个所有者。其他代码通过所有者读写，不直接改动文件或数据表。包名省略 `internal/core/` 前缀。

### 状态库

`<data_dir>/state.sqlite` 由 `state` 打开和关闭。

| 状态 | 所有者 |
| --- | --- |
| `<data_dir>/core.lock`、数据库连接、文件权限与事务入口 | `state/database`，由 `state` 组合 |
| 迁移与历史表结构 | `state/migration` |
| 安装、代次、启用状态、生效配置、Pending、配置发布、秘密引用、Journal、路由快照、运行状态、Adapter 实例授权、预装标记与组件操作锁 | `state/component` |
| 配置文件（Profile）、会话指派、组件方案与字段覆盖、方案绑定、组件与工具开关、会话访问设置 | `state/profile` |
| 聊天目录、命令菜单、Adapter 接收游标 | `state/chat` |
| 命令策略、全局拒绝名单、工具策略 | `state/policy` |
| 静态任务状态、动态任务 | `state/schedule` |
| 组件的会话历史 | `state/conversation` |
| 按钮 token | `state/button` |
| 管理员凭据、登录会话 | `state/admin` |
| 模型用量 | `state` |

### 数据目录中的其他文件

| 位置 | 所有者 | 说明 |
| --- | --- | --- |
| `core_config.json` | `settings` | Core 设置，管理接口和 Core 都经它写入 |
| `admin_token` | `auth` | 首次启动生成的管理员令牌 |
| `packages/` | `packages` 创建，`gc` 回收 | 不可变的程序包，图标、页面和示例图片从这里只读提供 |
| `plugins/<id>/` | `candidate` 准备数据库候选，`config` 写入配置快照 | 组件运行时由 SDK 持有其中的 `runtime.lock` 和数据库连接 |
| `plugin_data/<id>/` | `component/slots` 在启动组件时创建，`component` 清理 | 文件内容归组件。离线 `test` 命令改用临时目录 |
| `media/` | `media` | 暂存的媒体，随 Session 和配额回收 |
| `runtime/reply.sqlite` | `message` | 回复修饰，每次启动重建 |
| `logs/alonabot-<日期>.log` | `logging` | 日志原文与分卷 |
| `logs/trace.sqlite` | `tracing` | 调用步骤、日志位置与 Agent 执行记录 |
| `toolchain/`、`cache/` | `build` | 源码构建用的 Go 工具链与缓存 |

### 只在内存中的状态

| 状态 | 所有者 | 说明 |
| --- | --- | --- |
| 运行槽、操作队列、退出结果 | `component/slots` | 从取得进程或监听器时登记，资源全部归还后才能换成新的运行槽 |
| 准备中的候选 | `journal` | 提交前由它中止和清理。提交后进程与 Session 移交给 `component/slots` |
| 排队的事件 | `router` | Core 停止后不保留 |
| 日志与追踪查询的实时连接 | `internal/api/logs` | 游标交给客户端保存 |
| 资源遥测历史、计数器 | `telemetry`、`metrics` | 重启后清空 |

运行槽可以替换的条件是旧组件确认退出：同进程组件的 SDK 入口已返回，或独立进程已回收并且整棵进程树已清空。

### 组件自己的状态

| 状态 | 所有者 | Core 做什么 |
| --- | --- | --- |
| 受管 SQLite 中的业务表 | 组件 | 复制候选、控制何时打开，不修改内容 |
| 键值表 `_alonabot_kv` | 组件经 `sdk/kv` 读写 | 表结构由 `contracts/kv` 定义，`sdk/sqlitedb` 建表 |
| 外部数据库与自行管理的文件 | 组件 | 不创建、不校验、不备份 |
| Agent 的人格、会话目录与记忆 | `alonabot-agent` 的受管数据库 | 只保存会话正文 |
| WebUI 的主题、语言与侧栏偏好 | 浏览器的 `localStorage` | 不参与 |
| 独立 Bot 的接收游标 | `sdk/adapter`，位于 `<data_dir>/.alonabot-cursors/<adapter>/<instance>.cursor` | 独立 Bot 不启动 Core |

独立 Bot 启动时锁定同目录的 `.cursor.lock` 文件，停止时在回调全部返回后释放。`OnEvent` 成功返回后才保存新游标，返回错误或 panic 时保留旧游标。

### Core 不保存完整消息

- 事件队列只在内存中，日志只记录消息摘要。
- 回复修饰库只保存消息标识、前缀和提及。
- `conversation_entry` 按原文保存组件提交的 JSON。组件在其中或自己的数据库中保存消息链时，格式升级由组件处理。

## 跨表事务

一次操作需要修改多个业务包的表时，由 `state` 根包开启事务，让全部写入一起提交或回滚：

| 方法 | 一起修改的内容 |
| --- | --- |
| `Uninstall` | 停用组件，标记卸载，按范围清理数据与配置 |
| `DeleteUnreferencedGeneration` | 确认没有引用后，删除代次和秘密路径 |
| `DeleteInstanceState` | 已删除实例的游标、会话指派和访问名单引用 |
| `DeleteChat` | 聊天目录条目和它的会话指派 |
| `RewriteProfileFieldReferences` | 组件方案覆盖和 Pending 中对旧值的引用 |
| `SetToolPolicy` | 核对安装记录后保存整批工具策略 |

`PurgeObjects` 只列出卸载会清理的内容，供管理员确认。完全清理还会删除引用这个组件的配置文件记录，管理层另外查询并列出它们。

## SDK 键值与数据目录

- `component.DataDir(ctx)` 返回 `ctx` 所属组件的目录，所以同进程的多个组件各用自己的目录。独立进程的 `ctx` 没有绑定组件时，使用进程自己的 Session。
- SQLite 驱动只由 `sdk/sqlitedb`、`sdk/gormdb` 和 `sdk/kv` 链接。组件不导入它们时，程序中没有数据库驱动。

## 运行中的配置发布

`config/apply` 负责发布配置。热更新时先由运行中的组件确认，再更新状态库，避免状态库记录了组件没有采用的配置。用户可见的规则和端点见[组件配置更新](../reference/management/components/config-updates.md)。

1. 在组件锁内核对操作编号与基线。编号相同时返回上次的结果，基线不是当前生效配置时拒绝。
2. 创建 `config_operation` 记录，请求组件准备候选（`sdk.config.prepare`）。准备只校验和转换，不影响组件当前使用的配置。
3. 复核组件返回的配置，把秘密值换成引用后保存候选。`contracts/configschema` 根据变化的字段决定热更新还是重启。
4. 执行更新：
   - **热更新**：请求组件应用（`sdk.config.apply`）。组件确认后，同一个事务写入 `active_config`、结束操作并删除 Pending。
   - **重启**：丢弃组件中的候选，按[重载流程](runtime/hibernation.md#重载期间的请求)用新配置启动组件。

已休眠的组件先唤醒再按上面的步骤处理。组件已停用或启动失败时没有 Session 可以确认，Core 自己校验并提交配置，启用中的组件随后按新配置启动。

结果不明时，操作记为 `unknown`，由下一次查询或写入核对：

- 热更新向原来的 Session 查询（`sdk.config.status`）。只有这个 Session 确认后才提交。
- 重启核对状态库中已提交的修订号。

等待组件回应时不占用运行队列，其他组件的操作照常进行。操作的全部状态和转移规则在 [`transitions.go`](../../internal/core/config/apply/transitions.go)。

### 读取哪一份配置

| 用途 | 方法 | 内容 |
| --- | --- | --- |
| 运行当前代次 | `EffectiveGenerationConfig`、`EffectiveGenerationSecretPaths` | 包含热更新后的修改 |
| 回滚到旧代次 | `GenerationConfig` | 该代次最初的配置 |

垃圾回收会保留生效配置、Pending 和未完成操作引用的秘密。

SDK 在同一份快照中保存基础配置、修订号、[方案绑定与有效覆盖](runtime/profile-resolution.md#把覆盖下发给组件)。每个 Context 在创建时读取一次，所以一次调用中看到的配置不变。连接等资源由组件在 `OnConfigChanged` 中切换。
