# 数据库表结构

> [!TIP]
> 本文列出的数据表全部位于 SQLite 数据库：Core 状态库 `<data_dir>/state.sqlite` 与追踪库 `<data_dir>/logs/trace.sqlite`。
> 表名与所属包见[数据表总览](#数据表总览)，字段与键约束见[各表字段](#各表字段)。

## 数据表总览

| 表名 | 所属包 | 职责 |
| --- | --- | --- |
| [`model_usage`](#model_usage) | `internal/core/state` | 按实际请求长期保存统计维度和用量。 |
| [`executions`](#executions) | `internal/core/tracing` | 按追踪 ID 读取官方 Agent 的执行详情。 |
| [`schema_version`](#schema_version) | [`internal/core/state/migration`](../../../internal/core/state/migration/) | 记录状态库已完成的迁移版本，决定启动时需要执行的迁移。 |
| [`core_initialization`](#core_initialization) | [`internal/core/state/component`](../../../internal/core/state/component/) | 记录首次预装是否完成，避免后续启动重复执行首次预装。 |
| [`install`](#install) | [`internal/core/state/component`](../../../internal/core/state/component/) | 保存组件身份、程序来源、版本约束及卸载后保留的安装绑定。 |
| [`generation`](#generation) | [`internal/core/state/component`](../../../internal/core/state/component/) | 保存候选和已提交代次的初始配置及提交标记，支持更新和回滚。 |
| [`route_snapshot`](#route_snapshot) | [`internal/core/state/component`](../../../internal/core/state/component/) | 保存绑定代次和程序包的路由快照，候选阶段写入、提交后冻结，供恢复和休眠水合读取。 |
| [`plugin_state`](#plugin_state) | [`internal/core/state/component`](../../../internal/core/state/component/) | 保存组件启用意图、当前代次及 Adapter 实例访问模式。 |
| [`plugin_runtime`](#plugin_runtime) | [`internal/core/state/component`](../../../internal/core/state/component/) | 保存插件或 Agent 的实际运行状态、原因及唤醒和休眠记录。 |
| [`active_config`](#active_config) | [`internal/core/state/component`](../../../internal/core/state/component/) | 保存当前生效配置、修订号、秘密路径及校正记录。 |
| [`pending_config`](#pending_config) | [`internal/core/state/component`](../../../internal/core/state/component/) | 保存尚待应用的配置草稿，以及编辑所依据的代次和修订号。 |
| [`config_operation`](#config_operation) | [`internal/core/state/component`](../../../internal/core/state/component/) | 保存一次配置发布的候选、状态及结果，支持重复请求和丢失确认后的核对。 |
| [`journal`](#journal) | [`internal/core/state/component`](../../../internal/core/state/component/) | 记录组件候选操作的阶段和资源归属，支持崩溃恢复、提交与清理。 |
| [`secret`](#secret) | [`internal/core/state/component`](../../../internal/core/state/component/) | 保存组件秘密值的不可变版本，配置快照通过引用使用这些值。 |
| [`generation_secret_path`](#generation_secret_path) | [`internal/core/state/component`](../../../internal/core/state/component/) | 保存代次初始配置中按秘密字段处理的路径。 |
| [`plugin_operation`](#plugin_operation) | [`internal/core/state/component`](../../../internal/core/state/component/) | 保存插件动态上报的操作目录，供休眠恢复和权限目录读取。 |
| [`plugin_adapter_permission`](#plugin_adapter_permission) | [`internal/core/state/component`](../../../internal/core/state/component/) | 保存组件在收紧模式下允许访问的 Adapter 实例名单。 |
| [`profile`](#profile) | [`internal/core/state/profile`](../../../internal/core/state/profile/) | 保存 Profile 身份、平台覆盖及会话访问设置。 |
| [`profile_assignment`](#profile_assignment) | [`internal/core/state/profile`](../../../internal/core/state/profile/) | 将会话或实例缺省配置指定到一个 Profile。 |
| [`profile_override`](#profile_override) | [`internal/core/state/profile`](../../../internal/core/state/profile/) | 保存 Profile 对组件配置字段的原始 JSON 覆盖。 |
| [`profile_plugin`](#profile_plugin) | [`internal/core/state/profile`](../../../internal/core/state/profile/) | 保存 Profile 内的组件启用覆盖。 |
| [`profile_tool`](#profile_tool) | [`internal/core/state/profile`](../../../internal/core/state/profile/) | 保存 Profile 内工具或确认操作的策略覆盖。 |
| [`chat`](#chat) | [`internal/core/state/chat`](../../../internal/core/state/chat/) | 保存按 Adapter 实例区分的会话目录、标题与观察时间。 |
| [`adapter_cursor`](#adapter_cursor) | [`internal/core/state/chat`](../../../internal/core/state/chat/) | 保存 Adapter 实例的持久接收游标，供重新连接后继续接收。 |
| [`command_menu_account`](#command_menu_account) | [`internal/core/state/chat`](../../../internal/core/state/chat/) | 保存平台账号的菜单管理模式、同步状态及清理决定。 |
| [`command_menu_chat`](#command_menu_chat) | [`internal/core/state/chat`](../../../internal/core/state/chat/) | 保存账号与聊天的成员关系，供离群与重入时恢复菜单。 |
| [`command_menu_position`](#command_menu_position) | [`internal/core/state/chat`](../../../internal/core/state/chat/) | 保存远端菜单位置及最后成功写入的菜单所有者。 |
| [`command_policy`](#command_policy) | [`internal/core/state/policy`](../../../internal/core/state/policy/) | 保存组件或命令作用域的权限、启用和命名覆盖。 |
| [`global_deny`](#global_deny) | [`internal/core/state/policy`](../../../internal/core/state/policy/) | 保存 Adapter 范围内的用户或会话全局禁止记录。 |
| [`tool_policy`](#tool_policy) | [`internal/core/state/policy`](../../../internal/core/state/policy/) | 保存组件工具或操作的全局显式策略覆盖。 |
| [`conversation_entry`](#conversation_entry) | [`internal/core/state/conversation`](../../../internal/core/state/conversation/) | 按组件和会话键顺序保存组件提交的会话条目 JSON。 |
| [`button_token`](#button_token) | [`internal/core/state/button`](../../../internal/core/state/button/) | 将按钮 token 映射到路由、代次、目标及插件值或确认记录。 |
| [`scheduled_job`](#scheduled_job) | [`internal/core/state/schedule`](../../../internal/core/state/schedule/) | 保存静态声明任务的计时起点、间隔和暂停状态。 |
| [`dynamic_task`](#dynamic_task) | [`internal/core/state/schedule`](../../../internal/core/state/schedule/) | 保存动态创建的任务实例、触发计划和载荷。 |
| [`admin_credential`](#admin_credential) | [`internal/core/state/admin`](../../../internal/core/state/admin/) | 保存唯一管理员凭据的摘要及认证代次。 |
| [`admin_session`](#admin_session) | [`internal/core/state/admin`](../../../internal/core/state/admin/) | 保存管理员登录会话、CSRF 凭据和固定到期时间。 |
| [`capture`](#capture) | [`internal/core/tracing`](../../../internal/core/tracing/) | 保存追踪库格式、采集代次、提交水位和日志位置修复代次。 |
| [`traces`](#traces) | [`internal/core/tracing`](../../../internal/core/tracing/) | 保存根调用的摘要、状态及更新水位。 |
| [`spans`](#spans) | [`internal/core/tracing`](../../../internal/core/tracing/) | 保存调用步骤、父子关系、结果和回执统计。 |
| [`call_bindings`](#call_bindings) | [`internal/core/tracing`](../../../internal/core/tracing/) | 将 Session 内的 RPC 调用关联到 Span 和 Trace。 |
| [`log_files`](#log_files) | [`internal/core/tracing`](../../../internal/core/tracing/) | 保存原始日志文件的索引检查点，供增量回放和文件修复。 |
| [`log_locations`](#log_locations) | [`internal/core/tracing`](../../../internal/core/tracing/) | 保存日志记录的文件位置与追踪关联，供查询日志原文。 |
| [`capture_gaps`](#capture_gaps) | [`internal/core/tracing`](../../../internal/core/tracing/) | 保存采集丢失、文件变化或异常退出造成的可观察缺口。 |
| [`reply_decoration`](#reply_decoration) | [`internal/core/message`](../../../internal/core/message/) | 保存原 Session 发送消息的回复前缀和提及修饰；每次 Core 启动重建。 |

## 各表字段

### `schema_version`

| 字段 | SQLite 类型 | 非空 | 约束 | 默认值 | 字段作用 | 备注 |
| --- | --- | --- | --- | --- | --- | --- |
| `version` | INTEGER | 是 | — | — | 已完成的 schema 迁移版本 | 当前为 6。 |

### `core_initialization`

| 字段 | SQLite 类型 | 非空 | 约束 | 默认值 | 字段作用 | 备注 |
| --- | --- | --- | --- | --- | --- | --- |
| `id` | INTEGER | 是 | 主键；CHECK = 1 | — | 唯一记录键，固定为 1。 | — |
| `preinstalled` | INTEGER | 是 | — | — | 首次预装完成标记，0 为未完成，1 为完成。 | — |

### `install`

| 字段 | SQLite 类型 | 非空 | 约束 | 默认值 | 字段作用 | 备注 |
| --- | --- | --- | --- | --- | --- | --- |
| `plugin_id` | TEXT | 否 | 主键 | — | 所属组件 ID | 关联组件安装身份。 |
| `install_seq` | INTEGER | 是 | UNIQUE | — | 安装登记顺序 | 用于 first-wins 装配次序。 |
| `source` | TEXT | 是 | — | — | 绑定的组件来源 | 开发组件使用开发来源标识。 |
| `entrypoint` | TEXT | 是 | — | — | 组件可执行入口路径。 | — |
| `build_digest` | BLOB | 是 | — | — | 程序包的构建摘要，供程序身份绑定和恢复校验。 | — |
| `created_at` | INTEGER | 是 | — | — | 创建时刻，Unix 毫秒。 | — |
| `role` | TEXT | 是 | — | — | 组件角色：plugin、adapter、agent 或 webui。 | — |
| `adapter_id` | TEXT | 是 | — | — | Adapter 组件声明的平台类型 | 其他角色为空串。 |
| `version` | TEXT | 是 | — | — | 组件程序版本。 | — |
| `publisher_key_id` | TEXT | 是 | — | — | 历史发布者指纹 | 新安装及成功更新或重装后为空串。 |
| `pin` | TEXT | 是 | — | — | 固定版本约束 | 空串表示解除固定。 |
| `uninstalled` | INTEGER | 是 | — | — | 是否已卸载并保留身份和数据 | 0/1 布尔值。 |

### `generation`

| 字段 | SQLite 类型 | 非空 | 约束 | 默认值 | 字段作用 | 备注 |
| --- | --- | --- | --- | --- | --- | --- |
| `generation_id` | TEXT | 否 | 主键 | — | 关联的组件代次 ID。 | — |
| `plugin_id` | TEXT | 是 | 外键 → `install.plugin_id` | — | 所属组件 ID | 关联组件安装身份。 |
| `config_snapshot` | TEXT | 是 | — | — | 该代次初始配置 JSON | 回滚以此为准。 |
| `config_corrections` | TEXT | 是 | — | — | 该初始配置的校正记录 JSON。 | — |
| `created_at` | INTEGER | 是 | — | — | 创建时刻，Unix 毫秒。 | — |
| `committed_at` | INTEGER | 否 | — | — | 提交时刻，Unix 毫秒 | NULL 表示候选尚未提交。 |

### `route_snapshot`

| 字段 | SQLite 类型 | 非空 | 约束 | 默认值 | 字段作用 | 备注 |
| --- | --- | --- | --- | --- | --- | --- |
| `generation_id` | TEXT | 否 | 主键；外键 → `generation.generation_id`，删除级联 | — | 关联的组件代次 ID。 | — |
| `plugin_id` | TEXT | 是 | 外键 → `install.plugin_id` | — | 所属组件 ID | 关联组件安装身份。 |
| `routes` | BLOB | 是 | — | — | 按顺序保存的带长度前缀 Protobuf 路由描述。 | — |
| `route_hash` | BLOB | 是 | — | — | 路由声明的稳定摘要，供内容一致性校验。 | — |
| `build_digest` | BLOB | 是 | — | — | 程序包的构建摘要，供程序身份绑定和恢复校验。 | — |

### `plugin_state`

| 字段 | SQLite 类型 | 非空 | 约束 | 默认值 | 字段作用 | 备注 |
| --- | --- | --- | --- | --- | --- | --- |
| `plugin_id` | TEXT | 否 | 主键；外键 → `install.plugin_id` | — | 所属组件 ID | 关联组件安装身份。 |
| `active_generation` | TEXT | 否 | 外键 → `generation.generation_id` | — | 当前已提交代次 | NULL 表示尚无生效代次。 |
| `enabled` | INTEGER | 是 | — | `0` | 用户的启用意图，0/1 布尔值。 | — |
| `adapter_instances_restricted` | INTEGER | 是 | — | `0` | 实例访问是否收紧：0 允许全部 | 1 按 plugin_adapter_permission 名单，空名单拒绝全部。 |

### `plugin_runtime`

| 字段 | SQLite 类型 | 非空 | 约束 | 默认值 | 字段作用 | 备注 |
| --- | --- | --- | --- | --- | --- | --- |
| `plugin_id` | TEXT | 否 | 主键；外键 → `install.plugin_id` | — | 所属组件 ID | 关联组件安装身份。 |
| `state` | TEXT | 是 | CHECK 限定所列状态 | — | 运行状态：STOPPED、WAKING、ACTIVE、QUIESCING、SUSPENDED 或 FAILED。 | — |
| `reason` | TEXT | 是 | — | — | 最近一次状态变化的原因。 | — |
| `changed_at` | DATETIME | 是 | — | — | 最近一次状态变化时间，UTC time.Time。 | — |
| `last_wake_reason` | TEXT | 是 | — | — | 最近一次实际唤醒原因 | 空串表示尚未唤醒。 |
| `last_wake_at` | DATETIME | 是 | — | — | 最近一次实际唤醒时间 | 零时间表示尚未唤醒。 |
| `last_suspend_at` | DATETIME | 是 | — | — | 最近一次实际休眠时间 | 零时间表示尚未休眠。 |

### `active_config`

| 字段 | SQLite 类型 | 非空 | 约束 | 默认值 | 字段作用 | 备注 |
| --- | --- | --- | --- | --- | --- | --- |
| `plugin_id` | TEXT | 否 | 主键；外键 → `install.plugin_id`，删除级联 | — | 所属组件 ID | 关联组件安装身份。 |
| `generation_id` | TEXT | 是 | 外键 → `generation.generation_id` | — | 关联的组件代次 ID。 | — |
| `revision` | INTEGER | 是 | — | — | 当前生效配置的修订号。 | — |
| `config_json` | TEXT | 是 | — | `'{}'` | 完整配置 JSON | 秘密值保存为引用。 |
| `secret_paths` | TEXT | 是 | — | `'[]'` | 秘密字段路径的 JSON 数组。 | — |
| `corrections` | TEXT | 是 | — | `'[]'` | 配置校正记录的 JSON 数组。 | — |

### `pending_config`

| 字段 | SQLite 类型 | 非空 | 约束 | 默认值 | 字段作用 | 备注 |
| --- | --- | --- | --- | --- | --- | --- |
| `plugin_id` | TEXT | 否 | 主键；外键 → `install.plugin_id` | — | 所属组件 ID | 关联组件安装身份。 |
| `base_generation` | TEXT | 是 | — | — | 保存草稿时的 Active 代次 | 尚未激活时为空串。 |
| `config_json` | TEXT | 是 | — | — | 完整配置 JSON | 秘密值保存为引用。 |
| `updated_at` | INTEGER | 是 | — | — | 草稿最后写入时间，Unix 毫秒。 | — |
| `base_revision` | INTEGER | 是 | — | `0` | 编辑或发布所依据的配置修订号。 | — |

### `config_operation`

| 字段 | SQLite 类型 | 非空 | 约束 | 默认值 | 字段作用 | 备注 |
| --- | --- | --- | --- | --- | --- | --- |
| `operation_id` | TEXT | 否 | 主键 | — | 全局唯一的配置操作 ID | 重复请求复用原结果。 |
| `plugin_id` | TEXT | 是 | 外键 → `install.plugin_id`，删除级联 | — | 所属组件 ID | 关联组件安装身份。 |
| `base_generation` | TEXT | 是 | — | — | 编辑或发布所依据的代次 ID。 | — |
| `base_revision` | INTEGER | 是 | — | — | 编辑或发布所依据的配置修订号。 | — |
| `revision` | INTEGER | 是 | — | — | 该操作准备发布的目标修订号。 | — |
| `session_id` | TEXT | 是 | — | — | 执行配置操作的原 Session 身份，用于核对确认结果。 | — |
| `state` | TEXT | 是 | — | — | 操作状态：preparing、prepared、applying、restarting、applied、failed 或 unknown。 | — |
| `mode` | TEXT | 是 | — | — | 配置应用方式：none、hot 或 restart | 准备完成前可为空串。 |
| `config_json` | TEXT | 是 | — | — | 完整配置 JSON | 秘密值保存为引用。 |
| `secret_paths` | TEXT | 是 | — | — | 秘密字段路径的 JSON 数组。 | — |
| `corrections` | TEXT | 是 | — | — | 配置校正记录的 JSON 数组。 | — |
| `changed_paths` | TEXT | 是 | — | — | 本次变化字段路径的 JSON 数组。 | — |
| `error_message` | TEXT | 是 | — | — | 完整的原始操作错误。 | — |
| `public_error_message` | TEXT | 是 | — | — | 操作发生时生成的脱敏错误，供管理响应使用。 | — |

### `journal`

| 字段 | SQLite 类型 | 非空 | 约束 | 默认值 | 字段作用 | 备注 |
| --- | --- | --- | --- | --- | --- | --- |
| `op_id` | TEXT | 否 | 主键 | — | 候选操作 ID。 | — |
| `plugin_id` | TEXT | 是 | 外键 → `install.plugin_id` | — | 所属组件 ID | 关联组件安装身份。 |
| `kind` | TEXT | 是 | — | — | 操作类型：first_install、reload、update 或 rollback。 | — |
| `expected_old` | TEXT | 是 | — | — | 提交时预期的旧代次 | 首次激活可为空串。 |
| `new_generation` | TEXT | 是 | — | — | 候选新代次 ID，在操作开始时分配。 | — |
| `phase` | TEXT | 是 | — | — | 恢复阶段：started、stopped_old、candidate_ready、prepared、failed、cleaned 或 committed。 | — |
| `package_dir` | TEXT | 是 | — | — | 本操作使用的不可变程序包目录。 | — |
| `database_path` | TEXT | 是 | — | — | 候选受管数据库路径 | NONE 后端为空串。 |
| `entrypoint` | TEXT | 是 | — | — | 组件可执行入口路径。 | — |
| `version` | TEXT | 是 | — | — | 组件程序版本。 | — |
| `publisher_key_id` | TEXT | 是 | — | — | 本次候选程序的发布者指纹。 | — |
| `build_digest` | BLOB | 是 | — | — | 程序包的构建摘要，供程序身份绑定和恢复校验。 | — |
| `session_id` | BLOB | 是 | — | — | 候选 Session 身份字节 | 握手前为空 BLOB。 |
| `owns_package` | INTEGER | 是 | — | — | 该程序包是否由本操作移入，决定失败时的清理归属。 | — |
| `was_running` | INTEGER | 是 | — | — | 操作前组件是否在运行。 | — |
| `was_enabled` | INTEGER | 是 | — | — | 操作前组件是否启用。 | — |
| `created_at` | INTEGER | 是 | — | — | 创建时刻，Unix 毫秒。 | — |
| `updated_at` | INTEGER | 是 | — | — | 最后更新时刻，Unix 毫秒。 | — |

### `secret`

| 字段 | SQLite 类型 | 非空 | 约束 | 默认值 | 字段作用 | 备注 |
| --- | --- | --- | --- | --- | --- | --- |
| `ref_id` | TEXT | 否 | 主键 | — | 秘密值版本的引用 ID。 | — |
| `plugin_id` | TEXT | 是 | 外键 → `install.plugin_id` | — | 所属组件 ID | 关联组件安装身份。 |
| `value` | BLOB | 是 | — | — | 秘密值原始字节 | 配置通过引用读取，数据库文件按受保护状态文件管理。 |
| `created_at` | INTEGER | 是 | — | — | 创建时刻，Unix 毫秒。 | — |

### `generation_secret_path`

| 字段 | SQLite 类型 | 非空 | 约束 | 默认值 | 字段作用 | 备注 |
| --- | --- | --- | --- | --- | --- | --- |
| `generation_id` | TEXT | 是 | 联合主键第 1 列；外键 → `generation.generation_id` | — | 关联的组件代次 ID。 | — |
| `path` | TEXT | 是 | 联合主键第 2 列 | — | 代次初始配置中的秘密字段路径。 | — |

### `plugin_operation`

| 字段 | SQLite 类型 | 非空 | 约束 | 默认值 | 字段作用 | 备注 |
| --- | --- | --- | --- | --- | --- | --- |
| `plugin_id` | TEXT | 是 | 联合主键第 1 列 | — | 动态操作所属组件 ID | 此表通过组件生命周期显式清理。 |
| `name` | TEXT | 是 | 联合主键第 2 列 | — | 完整动态操作名，例如 agent/search 或 mcp/server/tool。 | — |
| `default_policy` | INTEGER | 是 | — | — | 操作声明的默认权限策略，保存 ToolPolicy 枚举数值。 | — |
| `effect` | INTEGER | 是 | — | — | 操作副作用类别，保存 ToolEffect 枚举数值。 | — |
| `updated_at` | TEXT | 是 | — | — | 目录同步时间，UTC RFC3339Nano 文本。 | — |

### `plugin_adapter_permission`

| 字段 | SQLite 类型 | 非空 | 约束 | 默认值 | 字段作用 | 备注 |
| --- | --- | --- | --- | --- | --- | --- |
| `plugin_id` | TEXT | 是 | 联合主键第 1 列；外键 → `install.plugin_id` | — | 所属组件 ID | 关联组件安装身份。 |
| `adapter_instance_id` | TEXT | 是 | 联合主键第 2 列 | — | 收紧模式下允许访问的 Adapter 实例 ID。 | — |

### `profile`

| 字段 | SQLite 类型 | 非空 | 约束 | 默认值 | 字段作用 | 备注 |
| --- | --- | --- | --- | --- | --- | --- |
| `id` | TEXT | 否 | 主键 | — | Profile ID | 基础 Profile 固定为 default。 |
| `name` | TEXT | 是 | UNIQUE | — | Profile 显示名称，同库唯一。 | — |
| `color` | TEXT | 是 | — | — | Profile 界面颜色标识。 | — |
| `profile_seq` | INTEGER | 是 | UNIQUE | — | 创建顺序，同库唯一。 | — |
| `platform_settings` | TEXT | 是 | — | `'{}'` | 平台覆盖 JSON | {} 和字段 null 表示继承；default 的平台值由 core_config.json 提供。 |
| `session_access_mode` | TEXT | 是 | CHECK all/allow/deny | `'all'` | 会话访问模式：all、allow 或 deny。 | — |
| `session_access_sessions` | TEXT | 是 | — | `'[]'` | 有序会话身份 JSON 数组，每项含 instance 与 session | allow 配合空数组拒绝全部会话。 |

### `profile_assignment`

| 字段 | SQLite 类型 | 非空 | 约束 | 默认值 | 字段作用 | 备注 |
| --- | --- | --- | --- | --- | --- | --- |
| `instance` | TEXT | 是 | 联合主键第 1 列 | — | Adapter 实例 ID。 | — |
| `session` | TEXT | 是 | 联合主键第 2 列 | — | 完整 SID | 空串表示该实例的缺省指定。 |
| `profile_id` | TEXT | 是 | 外键 → `profile.id`，删除级联 | — | 所属或被指定的 Profile ID。 | — |

### `profile_override`

| 字段 | SQLite 类型 | 非空 | 约束 | 默认值 | 字段作用 | 备注 |
| --- | --- | --- | --- | --- | --- | --- |
| `profile_id` | TEXT | 是 | 联合主键第 1 列；外键 → `profile.id`，删除级联 | — | 所属或被指定的 Profile ID。 | — |
| `plugin_id` | TEXT | 是 | 联合主键第 2 列；外键 → `install.plugin_id`，删除级联 | — | 所属组件 ID | 关联组件安装身份。 |
| `path` | TEXT | 是 | 联合主键第 3 列 | — | 组件配置中的被覆盖字段路径。 | — |
| `value` | TEXT | 是 | — | — | 覆盖值的原始 JSON，包括暂时失效的字段。 | — |

### `profile_plugin`

| 字段 | SQLite 类型 | 非空 | 约束 | 默认值 | 字段作用 | 备注 |
| --- | --- | --- | --- | --- | --- | --- |
| `profile_id` | TEXT | 是 | 联合主键第 1 列；外键 → `profile.id`，删除级联 | — | 所属或被指定的 Profile ID。 | — |
| `plugin_id` | TEXT | 是 | 联合主键第 2 列；外键 → `install.plugin_id`，删除级联 | — | 所属组件 ID | 关联组件安装身份。 |
| `enabled` | INTEGER | 是 | — | — | 该 Profile 内组件是否启用 | 缺少记录时按启用处理。 |

### `profile_tool`

| 字段 | SQLite 类型 | 非空 | 约束 | 默认值 | 字段作用 | 备注 |
| --- | --- | --- | --- | --- | --- | --- |
| `profile_id` | TEXT | 是 | 联合主键第 1 列；外键 → `profile.id`，删除级联 | — | 所属或被指定的 Profile ID。 | — |
| `plugin_id` | TEXT | 是 | 联合主键第 2 列；外键 → `install.plugin_id`，删除级联 | — | 所属组件 ID | 关联组件安装身份。 |
| `name` | TEXT | 是 | 联合主键第 3 列 | — | 工具或确认操作的名称。 | — |
| `operation` | INTEGER | 是 | 联合主键第 4 列 | — | 0 表示工具，1 表示确认操作。 | — |
| `policy` | TEXT | 是 | — | — | 显式策略 allow、confirm 或 deny | 设置 inherit 时删除覆盖记录。 |

### `chat`

| 字段 | SQLite 类型 | 非空 | 约束 | 默认值 | 字段作用 | 备注 |
| --- | --- | --- | --- | --- | --- | --- |
| `adapter_id` | TEXT | 是 | — | — | 平台 Adapter 类型标识。 | — |
| `chat_id` | TEXT | 是 | 联合主键第 2 列 | — | 带会话类型前缀的会话 ID。 | — |
| `chat_type` | TEXT | 是 | — | — | 会话类型：private、group、channel 或 other。 | — |
| `title` | TEXT | 是 | — | — | 最近观察到的会话标题。 | — |
| `instance_id` | TEXT | 是 | 联合主键第 1 列 | — | Adapter 实例 ID。 | — |
| `first_seen` | INTEGER | 是 | — | — | 首次观察时刻，Unix 毫秒。 | — |
| `last_seen` | INTEGER | 是 | — | — | 最后观察时刻，Unix 毫秒。 | — |

### `adapter_cursor`

| 字段 | SQLite 类型 | 非空 | 约束 | 默认值 | 字段作用 | 备注 |
| --- | --- | --- | --- | --- | --- | --- |
| `instance_id` | TEXT | 否 | 主键 | — | Adapter 实例 ID。 | — |
| `plugin_id` | TEXT | 是 | 外键 → `install.plugin_id` | — | 所属组件 ID | 关联组件安装身份。 |
| `cursor` | BLOB | 是 | — | — | Adapter 定义的不透明接收游标字节。 | — |
| `updated_at` | INTEGER | 是 | — | — | 最后更新时刻，Unix 毫秒。 | — |

### `command_menu_account`

| 字段 | SQLite 类型 | 非空 | 约束 | 默认值 | 字段作用 | 备注 |
| --- | --- | --- | --- | --- | --- | --- |
| `id` | TEXT | 是 | 主键 | — | 由 Adapter ID 和账号 ID 顺序编码成 JSON 的稳定主键。 | — |
| `adapter_id` | TEXT | 是 | — | — | 平台 Adapter 类型标识。 | — |
| `account_id` | TEXT | 是 | — | — | 平台账号 ID。 | — |
| `mode` | TEXT | 是 | — | — | 已接纳的菜单管理模式，auto 或 manual。 | — |
| `ready` | INTEGER | 是 | — | — | 该账号的菜单同步是否已完成。 | — |
| `last_error` | TEXT | 是 | — | — | 最近一次菜单同步错误。 | — |
| `clear_automatic` | INTEGER | 是 | — | — | 转为手动模式时是否清理原自动菜单，重入后继续执行该决定。 | — |

### `command_menu_chat`

| 字段 | SQLite 类型 | 非空 | 约束 | 默认值 | 字段作用 | 备注 |
| --- | --- | --- | --- | --- | --- | --- |
| `id` | TEXT | 是 | 主键 | — | 由 Adapter、账号和聊天 ID 顺序编码成 JSON 的稳定主键。 | — |
| `adapter_id` | TEXT | 是 | — | — | 平台 Adapter 类型标识。 | — |
| `account_id` | TEXT | 是 | — | — | 平台账号 ID。 | — |
| `chat_id` | TEXT | 是 | — | — | 带会话类型前缀的会话 ID。 | — |
| `active` | INTEGER | 是 | — | — | 账号是否仍在该聊天中 | 离开记录保留供重入恢复。 |

### `command_menu_position`

| 字段 | SQLite 类型 | 非空 | 约束 | 默认值 | 字段作用 | 备注 |
| --- | --- | --- | --- | --- | --- | --- |
| `id` | TEXT | 是 | 主键 | — | 由完整有序位置字段生成的 JSON 主键，精确区分空语言和空成员位置。 | — |
| `adapter_id` | TEXT | 是 | — | — | 平台 Adapter 类型标识。 | — |
| `account_id` | TEXT | 是 | — | — | 平台账号 ID。 | — |
| `scope` | TEXT | 是 | — | — | 平台菜单作用域。 | — |
| `chat_id` | TEXT | 是 | — | — | 菜单位置的聊天 ID | 全局等作用域可为空串。 |
| `user_id` | TEXT | 是 | — | — | 菜单位置的成员 ID | 非成员作用域可为空串。 |
| `language_code` | TEXT | 是 | — | — | 菜单语言代码 | 空串表示默认语言位置。 |
| `mode` | TEXT | 是 | — | — | 最后成功写入的菜单管理模式。 | — |
| `owner_plugin_id` | TEXT | 是 | — | — | 最后成功写入该整份菜单的组件 ID。 | — |

### `command_policy`

| 字段 | SQLite 类型 | 非空 | 约束 | 默认值 | 字段作用 | 备注 |
| --- | --- | --- | --- | --- | --- | --- |
| `plugin_id` | TEXT | 是 | 联合主键第 1 列；外键 → `install.plugin_id` | — | 所属组件 ID | 关联组件安装身份。 |
| `scope` | TEXT | 是 | 联合主键第 2 列 | — | 策略服务编码的组件或命令作用域。 | — |
| `permissions` | TEXT | 否 | — | — | 权限名 JSON 数组 | NULL 表示继承，[] 表示显式空列表。 |
| `enabled` | INTEGER | 否 | — | — | 可空启用覆盖 | NULL 表示继承，0/1 为显式关闭/开启。 |
| `names` | TEXT | 否 | — | — | 命令路径列表 JSON | 第一项为主名，其余为别名，NULL 表示无命名覆盖。 |

### `global_deny`

| 字段 | SQLite 类型 | 非空 | 约束 | 默认值 | 字段作用 | 备注 |
| --- | --- | --- | --- | --- | --- | --- |
| `kind` | TEXT | 是 | 联合主键第 1 列 | — | 禁止对象类型，由策略服务校验。 | — |
| `adapter_id` | TEXT | 是 | 联合主键第 2 列 | — | 平台 Adapter 类型标识。 | — |
| `subject_id` | TEXT | 是 | 联合主键第 3 列 | — | 被禁止的用户或会话身份。 | — |

### `tool_policy`

| 字段 | SQLite 类型 | 非空 | 约束 | 默认值 | 字段作用 | 备注 |
| --- | --- | --- | --- | --- | --- | --- |
| `plugin_id` | TEXT | 是 | 联合主键第 1 列；外键 → `install.plugin_id` | — | 所属组件 ID | 关联组件安装身份。 |
| `service_name` | TEXT | 是 | 联合主键第 2 列 | — | 工具或完整操作的策略键名称。 | — |
| `policy` | INTEGER | 是 | — | — | 显式执行策略，保存 ToolPolicy 枚举数值 | `policy` 与 `permissions` 均未覆盖时删除记录。 |
| `permissions` | TEXT | 否 | — | — | 管理员附加的全局用户权限 JSON 数组（仅收紧 AND 叠加） | `NULL` 表示不附加用户权限限制；非空数组表示需满足任一项。 |

### `conversation_entry`

| 字段 | SQLite 类型 | 非空 | 约束 | 默认值 | 字段作用 | 备注 |
| --- | --- | --- | --- | --- | --- | --- |
| `plugin_id` | TEXT | 是 | 联合主键第 1 列；外键 → `install.plugin_id` | — | 所属组件 ID | 关联组件安装身份。 |
| `conversation_key` | TEXT | 是 | 联合主键第 2 列 | — | 组件自行选择的会话键。 | — |
| `seq` | INTEGER | 是 | 联合主键第 3 列 | — | 该组件会话内递增的条目序号。 | — |
| `entry_json` | TEXT | 是 | — | — | 组件提交的原始会话条目 JSON。 | — |
| `created_at` | INTEGER | 是 | — | — | 创建时刻，Unix 毫秒。 | — |

### `button_token`

| 字段 | SQLite 类型 | 非空 | 约束 | 默认值 | 字段作用 | 备注 |
| --- | --- | --- | --- | --- | --- | --- |
| `token` | TEXT | 否 | 主键 | — | 按钮携带的查找 token。 | — |
| `purpose` | TEXT | 是 | CHECK plugin/confirm | — | plugin 表示插件动作，confirm 表示 Core 确认记录。 | — |
| `plugin_id` | TEXT | 是 | 外键 → `install.plugin_id` | — | 所属组件 ID | 关联组件安装身份。 |
| `route_id` | TEXT | 是 | — | — | 按钮指向的路由 ID。 | — |
| `action_id` | TEXT | 是 | — | — | 按钮动作 ID。 | — |
| `action_schema_version` | INTEGER | 是 | — | — | 按钮动作载荷的 Schema 版本。 | — |
| `generation_id` | TEXT | 是 | 外键 → `generation.generation_id` | — | 关联的组件代次 ID。 | — |
| `adapter_id` | TEXT | 是 | — | — | 平台 Adapter 类型标识。 | — |
| `instance_id` | TEXT | 是 | — | — | Adapter 实例 ID。 | — |
| `account_id` | TEXT | 是 | — | — | 平台账号 ID。 | — |
| `chat_id` | TEXT | 是 | — | — | 带会话类型前缀的会话 ID。 | — |
| `thread_id` | TEXT | 是 | — | — | 话题 ID | 空串表示无话题。 |
| `value` | TEXT | 是 | — | — | plugin 用途保存插件 JSON 值，confirm 用途保存确认记录 ID。 | — |
| `expires_at` | INTEGER | 是 | — | — | 固定到期时刻，Unix 毫秒。 | — |

### `scheduled_job`

| 字段 | SQLite 类型 | 非空 | 约束 | 默认值 | 字段作用 | 备注 |
| --- | --- | --- | --- | --- | --- | --- |
| `plugin_id` | TEXT | 是 | 联合主键第 1 列；外键 → `install.plugin_id` | — | 所属组件 ID | 关联组件安装身份。 |
| `job_id` | TEXT | 是 | 联合主键第 2 列 | — | 静态调度作业的稳定 ID。 | — |
| `anchor` | INTEGER | 是 | — | — | interval 计时起点，Unix 纳秒 | cron 作业为 0。 |
| `interval` | INTEGER | 是 | — | — | 间隔时长，纳秒 | cron 作业为 0。 |
| `paused` | INTEGER | 是 | — | — | 静态作业是否暂停。 | — |

### `dynamic_task`

| 字段 | SQLite 类型 | 非空 | 约束 | 默认值 | 字段作用 | 备注 |
| --- | --- | --- | --- | --- | --- | --- |
| `plugin_id` | TEXT | 是 | 联合主键第 1 列；外键 → `install.plugin_id` | — | 所属组件 ID | 关联组件安装身份。 |
| `name` | TEXT | 是 | 联合主键第 2 列 | — | 已声明的动态任务名称。 | — |
| `key` | TEXT | 是 | 联合主键第 3 列 | — | 同一任务定义下的实例键。 | — |
| `at` | INTEGER | 是 | — | — | 一次性触发时刻，Unix 毫秒 | 周期任务为 0。 |
| `interval` | INTEGER | 是 | — | — | 固定间隔时长，纳秒 | 其他触发方式为 0。 |
| `cron` | TEXT | 是 | — | — | cron 表达式 | 其他触发方式为空串。 |
| `timezone` | TEXT | 是 | — | — | cron 的时区设置。 | — |
| `payload_json` | TEXT | 是 | — | — | 任务实例载荷 JSON。 | — |
| `anchor` | INTEGER | 是 | — | — | 固定间隔任务起点，Unix 纳秒 | 未设置时为 0。 |
| `created_at` | INTEGER | 是 | — | — | 创建或替换实例的时刻，Unix 纳秒。 | — |

### `admin_credential`

| 字段 | SQLite 类型 | 非空 | 约束 | 默认值 | 字段作用 | 备注 |
| --- | --- | --- | --- | --- | --- | --- |
| `id` | INTEGER | 是 | 主键；CHECK = 1 | — | 唯一凭据记录键，固定为 1。 | — |
| `token_sha256` | BLOB | 是 | — | — | 管理员 token 的摘要字节。 | — |
| `auth_generation` | INTEGER | 是 | — | — | 认证代次，供凭据变更后撤销旧会话。 | — |
| `updated_at` | INTEGER | 是 | — | — | 最后更新时刻，Unix 毫秒。 | — |

### `admin_session`

| 字段 | SQLite 类型 | 非空 | 约束 | 默认值 | 字段作用 | 备注 |
| --- | --- | --- | --- | --- | --- | --- |
| `session_id` | TEXT | 否 | 主键 | — | 管理员登录会话 ID。 | — |
| `csrf_token` | TEXT | 是 | — | — | 会话绑定的 CSRF 凭据。 | — |
| `auth_generation` | INTEGER | 是 | — | — | 认证代次，供凭据变更后撤销旧会话。 | — |
| `expires_at` | INTEGER | 是 | — | — | 固定到期时刻，Unix 毫秒。 | — |

### `capture`

| 字段 | SQLite 类型 | 非空 | 约束 | 默认值 | 字段作用 | 备注 |
| --- | --- | --- | --- | --- | --- | --- |
| `id` | INTEGER | 是 | 主键；CHECK = 1 | — | 唯一采集状态记录键，固定为 1。 | — |
| `version` | INTEGER | 是 | — | — | 追踪库自身的结构版本。 | — |
| `epoch` | TEXT | 是 | — | — | 当前追踪库的采集代次标识，供查询游标核对身份。 | — |
| `seq` | INTEGER | 是 | — | `0` | 最近一次已提交的变更序号。 | — |
| `location_revision` | INTEGER | 是 | — | `0` | 日志文件位置被重建时推进的修复代次。 | — |
| `clean` | INTEGER | 是 | — | `1` | 上次采集是否正常关闭，0/1 布尔值。 | — |
| `observed` | INTEGER | 是 | — | `0` | 最近一次提交的观察时间，Unix 纳秒。 | — |

### `traces`

`traces_retention` 索引覆盖 `observed_at`、`trace_id`，供到期和超预算清理按时间查找，追踪库打开时补建。

| 字段 | SQLite 类型 | 非空 | 约束 | 默认值 | 字段作用 | 备注 |
| --- | --- | --- | --- | --- | --- | --- |
| `trace_id` | TEXT | 否 | 主键 | — | 根调用的 Trace ID。 | — |
| `root_span_id` | TEXT | 否 | — | — | 根 Span ID | NULL 表示根步骤尚未确定。 |
| `event_id` | TEXT | 是 | — | — | 根调用关联的事件 ID。 | — |
| `event_type` | TEXT | 是 | — | — | 根事件类型。 | — |
| `root_category` | TEXT | 是 | — | — | 根步骤类别，如 command、event 或 service。 | — |
| `title` | TEXT | 是 | — | — | 根调用显示标题。 | — |
| `source` | TEXT | 是 | — | — | 步骤或日志归属的来源标识。 | — |
| `target` | TEXT | 是 | — | — | 调用目标摘要。 | — |
| `started_at` | INTEGER | 是 | — | — | 业务步骤开始时刻，Unix 纳秒。 | — |
| `observed_at` | INTEGER | 是 | — | — | 采集器观察到该记录的时刻，Unix 纳秒。 | — |
| `ended_at` | INTEGER | 否 | — | — | 结束时刻，Unix 纳秒 | NULL 表示尚未观察到结束。 |
| `status` | TEXT | 是 | — | — | 观察状态：running、succeeded、failed、denied、canceled 或 interrupted。 | — |
| `reason` | TEXT | 是 | — | — | 结果或缺口的具体原因。 | — |
| `incomplete` | INTEGER | 是 | — | `0` | 追踪是否存在采集缺口，0/1 布尔值。 | — |
| `expired` | INTEGER | 是 | — | `0` | 是否因保留清理而丢失部分追踪内容，0/1 布尔值。 | — |
| `first_seq` | INTEGER | 是 | — | — | 首次记录的提交序号。 | — |
| `last_seq` | INTEGER | 是 | — | — | 最近更新的提交序号。 | — |

### `spans`

| 字段 | SQLite 类型 | 非空 | 约束 | 默认值 | 字段作用 | 备注 |
| --- | --- | --- | --- | --- | --- | --- |
| `span_id` | TEXT | 否 | 主键 | — | 调用步骤 Span ID。 | — |
| `trace_id` | TEXT | 否 | — | — | 所属 Trace ID | NULL 表示尚未建立归属。 |
| `parent_span_id` | TEXT | 否 | — | — | 父 Span ID | 根步骤或父级未知时为 NULL。 |
| `category` | TEXT | 是 | — | — | 步骤类别，如 command、hook、tool 或 send。 | — |
| `operation` | TEXT | 是 | — | — | 被观察的操作标识。 | — |
| `name` | TEXT | 是 | — | — | 步骤显示名称。 | — |
| `source` | TEXT | 是 | — | — | 步骤或日志归属的来源标识。 | — |
| `target` | TEXT | 是 | — | — | 调用目标摘要。 | — |
| `started_at` | INTEGER | 是 | — | — | 业务步骤开始时刻，Unix 纳秒。 | — |
| `observed_at` | INTEGER | 是 | — | — | 采集器观察到该记录的时刻，Unix 纳秒。 | — |
| `ended_at` | INTEGER | 否 | — | — | 结束时刻，Unix 纳秒 | NULL 表示尚未观察到结束。 |
| `status` | TEXT | 是 | — | — | 观察状态：running、succeeded、failed、denied、canceled 或 interrupted。 | — |
| `error_code` | INTEGER | 是 | — | — | 协议错误码的整数值。 | — |
| `reason` | TEXT | 是 | — | — | 结果或缺口的具体原因。 | — |
| `partial` | INTEGER | 是 | — | — | 是否已有部分结果，0/1 布尔值。 | — |
| `phase` | TEXT | 是 | — | — | 步骤当前观察到的执行阶段。 | — |
| `matched_event_id` | TEXT | 是 | — | — | 等待或延续步骤匹配到的事件 ID。 | — |
| `ack_count` | INTEGER | 是 | — | — | 运行中累计观察到的增量确认数量。 | — |
| `receipt` | INTEGER | 是 | — | `0` | 平台发送结果的回执枚举值。 | — |
| `accepted` | INTEGER | 是 | — | `0` | 回执中已接受的目标数量。 | — |
| `rejected` | INTEGER | 是 | — | `0` | 回执中被拒绝的目标数量。 | — |
| `unknown` | INTEGER | 是 | — | `0` | 回执中结果未知的目标数量。 | — |
| `not_attempted` | INTEGER | 是 | — | `0` | 回执中尚未尝试的目标数量。 | — |
| `trace_link_reason` | TEXT | 是 | — | `''` | Trace 归属无法建立或存在冲突时的关联原因。 | — |
| `first_seq` | INTEGER | 是 | — | — | 首次记录的提交序号。 | — |
| `last_seq` | INTEGER | 是 | — | — | 最近更新的提交序号。 | — |

### `call_bindings`

| 字段 | SQLite 类型 | 非空 | 约束 | 默认值 | 字段作用 | 备注 |
| --- | --- | --- | --- | --- | --- | --- |
| `session_id` | TEXT | 是 | 联合主键第 1 列 | — | RPC 所属 Session 身份。 | — |
| `call_id` | TEXT | 是 | 联合主键第 2 列 | — | 该 Session 内的调用编号，保存为文本。 | — |
| `span_id` | TEXT | 是 | — | — | 调用步骤 Span ID。 | — |
| `trace_id` | TEXT | 否 | — | — | 所属 Trace ID | NULL 表示尚未建立归属。 |

### `log_files`

| 字段 | SQLite 类型 | 非空 | 约束 | 默认值 | 字段作用 | 备注 |
| --- | --- | --- | --- | --- | --- | --- |
| `file_id` | TEXT | 否 | 主键 | — | 原始日志文件的稳定文件标识。 | — |
| `local_day` | TEXT | 是 | — | — | 日志文件归属的本地日期。 | — |
| `volume` | INTEGER | 是 | — | — | 该日期内的日志分卷编号。 | — |
| `next_offset` | INTEGER | 是 | — | — | 下一次日志索引回放的起始字节偏移。 | — |

### `log_locations`

| 字段 | SQLite 类型 | 非空 | 约束 | 默认值 | 字段作用 | 备注 |
| --- | --- | --- | --- | --- | --- | --- |
| `record_id` | TEXT | 否 | 主键 | — | 日志记录的稳定 ID。 | — |
| `file_id` | TEXT | 是 | — | — | 原始日志文件的稳定文件标识。 | — |
| `local_day` | TEXT | 是 | — | — | 日志文件归属的本地日期。 | — |
| `volume` | INTEGER | 是 | — | — | 该日期内的日志分卷编号。 | — |
| `offset` | INTEGER | 是 | — | — | 记录在原始日志文件中的起始字节偏移。 | — |
| `length` | INTEGER | 是 | — | — | 该条原始记录占用的字节数。 | — |
| `logged_at` | INTEGER | 是 | — | — | 日志产生时刻，Unix 纳秒。 | — |
| `source` | TEXT | 是 | — | — | 步骤或日志归属的来源标识。 | — |
| `level` | INTEGER | 是 | — | — | slog 日志级别的整数值。 | — |
| `instance_id` | TEXT | 是 | — | `''` | 日志归属的 Adapter 实例 ID | 空串表示未指定。 |
| `trace_id` | TEXT | 否 | — | — | 所属 Trace ID | NULL 表示尚未建立归属。 |
| `span_id` | TEXT | 否 | — | — | 关联的 Span ID | NULL 表示尚未关联。 |
| `session_id` | TEXT | 是 | — | — | RPC 所属 Session 身份。 | — |
| `call_id` | TEXT | 是 | — | — | 该 Session 内的调用编号，保存为文本。 | — |
| `trace_hint` | TEXT | 是 | — | — | 原始日志携带的追踪身份提示，供后续关联核对。 | — |
| `first_seq` | INTEGER | 是 | — | — | 首次记录的提交序号。 | — |
| `last_seq` | INTEGER | 是 | — | — | 最近更新的提交序号。 | — |

### `capture_gaps`

| 字段 | SQLite 类型 | 非空 | 约束 | 默认值 | 字段作用 | 备注 |
| --- | --- | --- | --- | --- | --- | --- |
| `id` | INTEGER | 是 | 主键；AUTOINCREMENT | — | 自增缺口记录 ID。 | — |
| `reason` | TEXT | 是 | — | — | 结果或缺口的具体原因。 | — |
| `from_time` | INTEGER | 是 | — | — | 缺口时间范围起点，Unix 纳秒。 | — |
| `to_time` | INTEGER | 是 | — | — | 缺口时间范围终点，Unix 纳秒。 | — |
| `count` | INTEGER | 否 | — | — | 可确定的丢失数量 | NULL 表示数量未知。 |
| `trace_id` | TEXT | 否 | — | — | 缺口涉及的 Trace ID | NULL 表示未指定。 |
| `file_id` | TEXT | 否 | — | — | 缺口涉及的日志文件 | NULL 表示未指定。 |
| `first_seq` | INTEGER | 是 | — | — | 首次记录的提交序号。 | — |

### `reply_decoration`

| 字段 | SQLite 类型 | 非空 | 约束 | 默认值 | 字段作用 | 备注 |
| --- | --- | --- | --- | --- | --- | --- |
| `session` | TEXT | 是 | 联合主键第 1 列 | — | JSON 编码的 Caller，绑定原组件代次与 Session。 | — |
| `target_key` | TEXT | 是 | 联合主键第 2 列 | — | 目标、消息键及话题是否省略等字段的有序 JSON 编码。 | — |
| `prefix` | TEXT | 是 | — | — | 原发送消息的文本前缀，编辑消息时恢复。 | — |
| `mention` | BLOB | 否 | — | — | 原发送消息的提及修饰，保存为 MentionSegment 的 Protobuf 字节，编辑时恢复 | NULL 表示无提及。 |

### `model_usage`

状态库迁移 7；`model_usage_time` 索引按 `started_at_ms` 排序，`model_usage_user` 覆盖 `instance_id`、`user_id`、`started_at_ms`。各列均无默认值。

| 字段 | SQLite 类型 | 非空 | 约束 | 字段作用 |
| --- | --- | --- | --- | --- |
| `id` | TEXT | 是（写入校验） | 主键 | 实际上游请求的全局 ID |
| `trace_id`, `run_id`, `turn_id` | TEXT | 是 | — | 追踪、执行、可选轮次（无轮次为空串） |
| `instance_id`, `account_id`, `user_id`, `chat_id`, `plugin_id`, `profile_id` | TEXT | 是 | — | 父调用的实例、账号、请求者、会话、来源插件及 Profile；无对应身份时为空串 |
| `started_at_ms`, `duration_ms` | INTEGER | 是 | — | Unix 毫秒及耗时毫秒 |
| `status`, `error_code`, `fallback_reason` | TEXT | 是 | — | 结果、错误与回退原因码 |
| `target_provider`, `target_model`, `provider`, `model`, `key_id` | TEXT | 是 | — | 目标与实际路由、密钥代号 |
| `http_status`, `rate_limited` | INTEGER | 是 | — | HTTP 状态（无响应为 0）及限流标志 |
| `cooldown_ms`, `first_delta_ms` | INTEGER | 否 | — | 冷却时长及首增量延迟 |
| `input_tokens`, `output_tokens`, `reasoning_tokens`, `cache_read_tokens`, `cache_write_tokens` | INTEGER | 否 | — | 各项独立，NULL 表示未知 |

### `executions`

追踪库打开时增量建表。`executions_trace` 索引覆盖 `trace_id`、`started_at_ms`，`executions_time` 供到期清理按 `started_at_ms` 查找。另有三个按 `started_at_ms` 排序的部分索引：`executions_body`、`executions_preview` 分别只包含正文、预览非 NULL 的行，`executions_content` 包含任一内容非 NULL 的行，供超预算时按时间回收。各列均无默认值。

| 字段 | SQLite 类型 | 非空 | 约束 | 字段作用 |
| --- | --- | --- | --- | --- |
| `id` | TEXT | 是（写入校验） | 主键 | 全局事件 ID |
| `trace_id` | TEXT | 是 | — | RPC 追踪 ID |
| `started_at_ms` | INTEGER | 是 | — | 事件开始时间，Unix 毫秒 |
| `detail` | TEXT | 是 | — | 去掉正文和预览的事件 JSON |
| `body` | TEXT | 否 | — | 过滤后的正文 JSON |
| `preview` | TEXT | 否 | — | Base64 媒体副本 |
