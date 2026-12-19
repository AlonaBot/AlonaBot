# 状态归属

本页列出各类持久状态的位置与唯一所有者，以及跨表事务和运行中的配置发布，面向修改状态库、数据目录或配置发布的贡献者。
更新时机：新增持久状态或状态所有者变化时。

数据表的字段及键约束见[数据库表结构](database-schema.md)。

| 状态 | 唯一所有者 |
| --- | --- |
| `state.sqlite` 的 `model_usage` 与 `logs/trace.sqlite` 的 `executions` | `state` 按上游请求 ID 长期保存用量；`tracing` 按事件 ID 保存详情、正文与媒体。 |
| `<data_dir>/history.sqlite` | `internal/core/history` 独立迁移、清理消息正文并保存撤回墓碑。备份时停机后单独复制归档库，状态库备份不包含消息。配置开关归 `state/profile`。 |
| `<data_dir>/core.lock` 与 `state.sqlite` | 根包 `internal/core/state` 持有锁和连接，管理打开及关闭。锁的获取、连接设置与 PRAGMA、只读预检、文件权限、数据库日志、事务入口和共用错误及列名归 `state/database`。迁移列表、历史表模型和数据转换归 `state/migration` |
| 安装、代次、Active、启用状态、生效配置、修订号与操作、Pending、秘密引用、Journal、路由快照、运行状态、Adapter 实例授权、预装标记、插件操作锁 | `state/component` |
| Profile（含平台设置和会话访问属性）、字段覆盖、插件开关、工具与会话指定 | `state/profile` |
| 聊天目录、命令菜单、Adapter 游标 | `state/chat` |
| 独立 Bot 的接收游标 | `sdk/adapter` 在 `<data_dir>/.alonabot-cursors/<adapter>/<instance>.cursor` 保存不透明游标。启动读取前独占同目录的 `.cursor.lock` 文件，停机排空后释放锁。`OnEvent` 返回后原子替换游标。临时数据目录由 Bot 清理。 |
| 命令策略、全局拒绝、工具策略 | `state/policy` |
| 静态任务状态、动态任务 | `state/schedule` |
| 组件会话历史 | `state/conversation` |
| 按钮 token | `state/button` |
| 管理员凭据、登录会话 | `state/admin` |
| `<data_dir>/logs/trace.sqlite` 与日志文件位置 | `internal/core/tracing` 单协程维护追踪、Span、位置检查点与更新水位；原文及分卷由 `internal/core/logging` 拥有。追踪查询使用独立只读连接和固定日志目录中的普通文件句柄。`internal/core/manage` 管理 HTTP 游标和实时连接。只有位置重建推进日志位置修复代次，常规保留和关联更新保持游标有效。 |
| 组件当前运行槽、退出证据、操作队列及管理和遥测投影 | `internal/core/runtime`。槽在取得监听器或进程资源时登记。退出须确认 SDK 入口返回，或领头进程已回收且整棵树已清空。资源全部归还后才能替换运行槽。 |
| 单次组件候选、数据库和 PREPARED Session | `internal/core/journal` 按单次操作准备并登记资源。提交前由 Journal 中止和回收。状态库原子发布 Active 后，`internal/core/runtime` 接收候选的真实进程和 Session 结果。 |
| WebUI 组件、组件图标与配置示例图片（不可变包目录） | `internal/core` 只读提供；内容归组件发布者 |
| 官方 WebUI 的主题、语言与侧栏偏好（按源保存于 `localStorage`） | `alonabot-webui` 的浏览器端 |
| `<plugins>/<id>/runtime.lock`、插件受管 DB 连接 | 插件进程内的 `sdk` |
| 插件业务数据（受管 SQLite 候选文件） | 插件；Core 只负责候选复制与准入 |
| `_alonabot_kv` | `contracts/kv` 定义表结构与键值约束，`sdk/sqlitedb` 初始化，插件经 `sdk/kv` 管理键值。表随受管 SQLite 处理。 |
| `<data_dir>/toolchain/`、`<data_dir>/cache/`（源码构建的 Go 工具链与 GOCACHE、GOMODCACHE 等缓存） | `internal/core/manage` |
| `<data_dir>/plugin_data/<id>/` | `internal/core/runtime` 在启动时创建并下发路径（离线 `test` 由 CLI 准备临时目录），`internal/core/manage` 清理；文件由插件管理 |
| 插件自管的外部数据（外部数据库、框架外文件） | 插件；Core 不创建、不校验、不备份 |
| Agent 的人格表 `persona`、会话目录 `conversation_record` 与记忆 | 官方 Agent 的受管库：人格表与会话目录纳入初始迁移 ID:1，记忆保留 ID:2。会话正文归 Core，Agent 在追加成功后记录完整会话键，目录清理与追加/reset 复用会话锁。 |

根包协调 `Uninstall`、`DeleteUnreferencedGeneration`、`DeleteInstanceState`、`DeleteChat`、`RewriteProfileFieldReferences` 和 `SetToolPolicy`。这些操作跨越表的归属，需要共享一个事务，让外键清理、写入和校验一起提交或回滚。

`PurgeObjects` 在根包汇总卸载预览，沿用事务外逐表查询。完全清理时，管理层另查由安装外键级联删除的 Profile 记录，并排序后交给调用方确认。

Core 的事件队列在内存中，日志保存消息摘要，运行期回复数据库保存消息键、前缀和提及。Core 不维护完整消息链历史。`state.sqlite` 中的组件会话历史按原文保存和返回组件提交的 JSON，对其中自存的消息链不做迁移。组件自管的 SQLite、KV 或文件也可能保存消息链。

## SDK 键值与数据目录

`sdk/kv` 提供基于 Session 的键值存储；`component.DataDir(ctx)` 优先按 `ctx` 选择所属 Session，同进程插件各取自己的目录，独立进程在 `ctx` 未绑定时使用默认 Session。SQLite 驱动随 `sdk/sqlitedb`、`sdk/gormdb` 或 `sdk/kv` 按需链接，SDK 根包不引入驱动。

## 运行中的配置发布

`internal/core/manage` 拥有配置 apply 的逐组件操作，RPC 等待位于 Core 元数据运行循环外。`state/component` 在 `active_config` 一行保存当前代次、修订号和完整生效配置，在 `config_operation` 保存发布操作，代次提交同事务替换生效配置。运行读取经 `EffectiveGenerationConfig` 与 `EffectiveGenerationSecretPaths` 取当前值；回滚继续读取原始 `GenerationConfig`。GC 同时保护生效配置、Pending 和未完成操作的秘密引用。旧热更新内容随生效配置替换，代次初始配置仍由 `generation` 保留。

`contracts/configschema` 按准备后的实际变化分类；`sdk.config.prepare/apply/discard/status` 复用 REQUEST/RESPONSE，原 Session 按 operation ID 保存结果。SDK 通过一个原子快照发布基础配置、有效 Profile 覆盖及基础修订，所有 Context 在建立调用时只读一次。组件的资源切换归 `OnConfigChanged`，Profile 原有即时覆盖入口保持原义。
