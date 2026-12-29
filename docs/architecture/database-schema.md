# 数据库表结构

本页列出 Core 的三个 SQLite 文件和其中的全部数据表，面向需要判断数据存在哪里、由哪个包读写的贡献者。
更新时机：新增、删除、改名或移动数据表时。只改字段时不更新本页。

字段含义写在所属包的 Go 结构体注释里，用表名搜索 `TableName` 方法可以找到结构体；追踪库的结构体在 [`model.go`](../../internal/core/tracing/model.go) 和 [`execution.go`](../../internal/core/tracing/execution.go)。字段类型、约束和索引以各节链接的 SQL 为准。读写规则见[状态库规范](../standards/state-store.md)，数据归属见[状态归属](state-ownership.md)。

## 状态库 `<data_dir>/state.sqlite`

结构由[迁移 SQL](../../internal/core/state/migration/migrations/)依次建立。所属包省略 `internal/core/` 前缀。

| 表名 | 所属包 | 保存内容 |
| --- | --- | --- |
| `schema_version` | `state/migration` | 状态库已完成的迁移版本 |
| `core_initialization` | `state/component` | 首次预装是否已完成 |
| `install` | `state/component` | 组件身份、来源、版本约束，以及卸载后保留的记录 |
| `generation` | `state/component` | 候选和已提交代次的初始配置及提交时间 |
| `generation_secret_path` | `state/component` | 代次初始配置中的秘密字段路径 |
| `route_snapshot` | `state/component` | 代次的路由快照，供恢复和休眠水合读取 |
| `plugin_state` | `state/component` | 启用意图、当前代次和 Adapter 实例访问模式 |
| `plugin_runtime` | `state/component` | 插件或 Agent 的运行状态，以及最近的唤醒和休眠时间 |
| `active_config` | `state/component` | 当前生效配置及修订号 |
| `pending_config` | `state/component` | 尚未应用的配置草稿 |
| `config_operation` | `state/component` | 一次配置发布的候选、状态和结果 |
| `journal` | `state/component` | 候选操作的阶段和资源引用，供崩溃恢复 |
| `secret` | `state/component` | 秘密值的不可变版本，配置通过引用使用 |
| `plugin_operation` | `state/component` | 插件动态上报的操作目录 |
| `plugin_adapter_permission` | `state/component` | 组件限定访问时可用的 Adapter 实例 |
| `profile` | `state/profile` | Profile 身份、平台覆盖和会话访问设置 |
| `profile_assignment` | `state/profile` | 会话或实例使用哪个 Profile |
| `plugin_preset` | `state/profile` | 组件内的命名配置方案和创建顺序 |
| `plugin_preset_override` | `state/profile` | 每个方案按字段路径保存的原始 JSON 值，含已失效的覆盖 |
| `profile_plugin` | `state/profile` | Profile 内的组件开关与方案绑定，缺行时启用组件并使用基础配置 |
| `profile_tool` | `state/profile` | Profile 内工具或确认操作的策略 |
| `chat` | `state/chat` | 见过的会话、标题和观察时间 |
| `adapter_cursor` | `state/chat` | Adapter 实例的接收游标 |
| `command_menu_account` | `state/chat` | 平台账号的菜单管理模式和同步状态 |
| `command_menu_chat` | `state/chat` | 账号是否仍在聊天中 |
| `command_menu_position` | `state/chat` | 平台上每个菜单位置最后由谁写入 |
| `command_policy` | `state/policy` | 组件或命令的权限、启用和命名覆盖 |
| `global_deny` | `state/policy` | 被禁止的用户或会话 |
| `tool_policy` | `state/policy` | 工具或操作的全局策略覆盖 |
| `conversation_entry` | `state/conversation` | 组件按会话保存的 JSON 条目 |
| `button_token` | `state/button` | 按钮 token 对应的路由、目标和内容 |
| `scheduled_job` | `state/schedule` | 静态任务的计时起点、间隔和暂停状态 |
| `dynamic_task` | `state/schedule` | 动态任务的触发计划和参数 |
| `admin_credential` | `state/admin` | 管理员凭据的摘要 |
| `admin_session` | `state/admin` | 管理员登录会话 |
| `model_usage` | `state` | 每次模型请求的用量，长期保存 |

## 追踪库 `<data_dir>/logs/trace.sqlite`

所属包均为 `internal/core/tracing`，结构见 [`schema.sql`](../../internal/core/tracing/sql/schema.sql) 和打开时补建的 [`additions.sql`](../../internal/core/tracing/sql/additions.sql)。

| 表名 | 保存内容 |
| --- | --- |
| `capture` | 追踪库的版本、身份和提交进度 |
| `traces` | 每次根调用的摘要和状态 |
| `spans` | 调用步骤、父子关系和结果 |
| `call_bindings` | Session 内的 RPC 调用对应哪个步骤 |
| `log_files` | 每个原始日志文件的索引进度 |
| `log_locations` | 每条日志在文件中的位置及追踪归属 |
| `capture_gaps` | 采集丢失或文件变化造成的缺口 |
| `executions` | 组件上报的执行事件、正文和媒体预览 |

## 回复修饰库 `<data_dir>/runtime/reply.sqlite`

Core 每次启动都重建该文件。所属包为 `internal/core/message`，结构见 [`reply.sql`](../../internal/core/message/sql/reply.sql)。

| 表名 | 保存内容 |
| --- | --- |
| `reply_decoration` | 已发送消息的回复前缀和提及，编辑消息时恢复 |
