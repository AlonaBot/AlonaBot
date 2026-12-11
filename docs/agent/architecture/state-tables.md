# Core 状态库数据字典

本页列出 `<data_dir>/state.sqlite` 的全部数据表、职责和字段，供定位持久状态、追踪读写及检查迁移时查阅。表结构或字段语义变化时，同步维护本页及[状态归属](state-ownership.md)。

结构基线为本分支完成迁移 6 后的 **34 张表**，包含 `schema_version`。DDL 见[迁移目录](../../../internal/core/state/migration/migrations/)，读写实现归属见下表。正式版 `v0.6.0` 的 schema 5 在启动时升级，版本约束见[版本与兼容性](../standards/compatibility.md)。

## 数据表总览

| 表名 | 所有者 | 职责 |
| --- | --- | --- |
| [`schema_version`](#schema_version) | `state/migration` | 记录状态库已完成的迁移版本，决定启动时需要执行的迁移。 |
| [`core_initialization`](#core_initialization) | `state/component` | 记录首次预装是否完成，避免后续启动重复执行首次预装。 |
| [`install`](#install) | `state/component` | 保存组件身份、程序来源、版本约束及卸载后保留的安装绑定。 |
| [`generation`](#generation) | `state/component` | 保存候选和已提交代次的初始配置及提交标记，支持更新和回滚。 |
| [`route_snapshot`](#route_snapshot) | `state/component` | 保存绑定代次和程序包的路由快照，候选阶段写入、提交后冻结，供恢复和休眠水合读取。 |
| [`plugin_state`](#plugin_state) | `state/component` | 保存组件启用意图、当前代次及 Adapter 实例访问模式。 |
| [`plugin_runtime`](#plugin_runtime) | `state/component` | 保存插件或 Agent 的实际运行状态、原因及唤醒和休眠记录。 |
| [`active_config`](#active_config) | `state/component` | 保存当前生效配置、修订号、秘密路径及校正记录。 |
| [`pending_config`](#pending_config) | `state/component` | 保存尚待应用的配置草稿，以及编辑所依据的代次和修订号。 |
| [`config_operation`](#config_operation) | `state/component` | 保存一次配置发布的候选、状态及结果，支持重复请求和丢失确认后的核对。 |
| [`journal`](#journal) | `state/component` | 记录组件候选操作的阶段和资源归属，支持崩溃恢复、提交与清理。 |
| [`secret`](#secret) | `state/component` | 保存组件秘密值的不可变版本，配置快照通过引用使用这些值。 |
| [`generation_secret_path`](#generation_secret_path) | `state/component` | 保存代次初始配置中按秘密字段处理的路径。 |
| [`plugin_operation`](#plugin_operation) | `state/component` | 保存插件动态上报的操作目录，供休眠恢复和权限目录读取。 |
| [`plugin_adapter_permission`](#plugin_adapter_permission) | `state/component` | 保存组件在收紧模式下允许访问的 Adapter 实例名单。 |
| [`profile`](#profile) | `state/profile` | 保存 Profile 身份、平台覆盖及会话访问设置。 |
| [`profile_assignment`](#profile_assignment) | `state/profile` | 将会话或实例缺省配置指定到一个 Profile。 |
| [`profile_override`](#profile_override) | `state/profile` | 保存 Profile 对组件配置字段的原始 JSON 覆盖。 |
| [`profile_plugin`](#profile_plugin) | `state/profile` | 保存 Profile 内的组件启用覆盖。 |
| [`profile_tool`](#profile_tool) | `state/profile` | 保存 Profile 内工具或确认操作的策略覆盖。 |
| [`chat`](#chat) | `state/chat` | 保存按 Adapter 实例区分的会话目录、标题与观察时间。 |
| [`adapter_cursor`](#adapter_cursor) | `state/chat` | 保存 Adapter 实例的持久接收游标，供重新连接后继续接收。 |
| [`command_menu_account`](#command_menu_account) | `state/chat` | 保存平台账号的菜单管理模式、同步状态及清理决定。 |
| [`command_menu_chat`](#command_menu_chat) | `state/chat` | 保存账号与聊天的成员关系，供离群与重入时恢复菜单。 |
| [`command_menu_position`](#command_menu_position) | `state/chat` | 保存远端菜单位置及最后成功写入的菜单所有者。 |
| [`command_policy`](#command_policy) | `state/policy` | 保存组件或命令作用域的权限、启用和命名覆盖。 |
| [`global_deny`](#global_deny) | `state/policy` | 保存 Adapter 范围内的用户或会话全局禁止记录。 |
| [`tool_policy`](#tool_policy) | `state/policy` | 保存组件工具或操作的全局显式策略覆盖。 |
| [`conversation_entry`](#conversation_entry) | `state/conversation` | 按组件和会话键顺序保存组件提交的会话条目 JSON。 |
| [`button_token`](#button_token) | `state/button` | 将按钮 token 映射到路由、代次、目标及插件值或确认记录。 |
| [`scheduled_job`](#scheduled_job) | `state/schedule` | 保存静态声明任务的计时起点、间隔和暂停状态。 |
| [`dynamic_task`](#dynamic_task) | `state/schedule` | 保存动态创建的任务实例、触发计划和载荷。 |
| [`admin_credential`](#admin_credential) | `state/admin` | 保存唯一管理员凭据的摘要及认证代次。 |
| [`admin_session`](#admin_session) | `state/admin` | 保存管理员登录会话、CSRF 凭据和固定到期时间。 |

## 各表字段

`plugin_id` 沿用组件身份的存储名称，具体覆盖角色由对应表的职责决定。SQLite 布尔值保存为 INTEGER 的 0/1；DATETIME 字段按 UTC 读取，整数时间按各行注明的单位读取。`PK n` 表示联合主键中的顺序，外键后的级联说明来自实际 DDL。

### `schema_version`

实现：[migration/migration.go](../../../internal/core/state/migration/migration.go)。

| 字段 | SQLite 类型 | 约束与默认值 | 字段作用 |
| --- | --- | --- | --- |
| `version` | INTEGER | NOT NULL | 已完成的 schema 迁移版本；当前为 6。 |

### `core_initialization`

实现：[component/preinstall.go](../../../internal/core/state/component/preinstall.go)。

| 字段 | SQLite 类型 | 约束与默认值 | 字段作用 |
| --- | --- | --- | --- |
| `id` | INTEGER | PK 1；CHECK = 1 | 唯一记录键，固定为 1。 |
| `preinstalled` | INTEGER | NOT NULL | 首次预装完成标记，0 为未完成，1 为完成。 |

### `install`

实现：[component/installs.go](../../../internal/core/state/component/installs.go)。

| 字段 | SQLite 类型 | 约束与默认值 | 字段作用 |
| --- | --- | --- | --- |
| `plugin_id` | TEXT | PK 1 | 所属组件 ID；关联组件安装身份。 |
| `install_seq` | INTEGER | NOT NULL；UNIQUE | 安装登记顺序；用于 first-wins 装配次序。 |
| `source` | TEXT | NOT NULL | 绑定的组件来源；开发组件使用开发来源标识。 |
| `entrypoint` | TEXT | NOT NULL | 组件可执行入口路径。 |
| `build_digest` | BLOB | NOT NULL | 程序包的构建摘要，供程序身份绑定和恢复校验。 |
| `created_at` | INTEGER | NOT NULL | 创建时刻，Unix 毫秒。 |
| `role` | TEXT | NOT NULL | 组件角色：plugin、adapter、agent 或 webui。 |
| `adapter_id` | TEXT | NOT NULL | Adapter 组件声明的平台类型；其他角色为空串。 |
| `version` | TEXT | NOT NULL | 组件程序版本。 |
| `publisher_key_id` | TEXT | NOT NULL | 历史发布者指纹；新安装及成功更新或重装后为空串。 |
| `pin` | TEXT | NOT NULL | 固定版本约束；空串表示解除固定。 |
| `uninstalled` | INTEGER | NOT NULL | 是否已卸载并保留身份和数据；0/1 布尔值。 |

### `generation`

实现：[component/activation.go](../../../internal/core/state/component/activation.go)。

| 字段 | SQLite 类型 | 约束与默认值 | 字段作用 |
| --- | --- | --- | --- |
| `generation_id` | TEXT | PK 1 | 关联的组件代次 ID。 |
| `plugin_id` | TEXT | NOT NULL；外键 → `install.plugin_id` | 所属组件 ID；关联组件安装身份。 |
| `config_snapshot` | TEXT | NOT NULL | 该代次初始配置 JSON；回滚以此为准。 |
| `config_corrections` | TEXT | NOT NULL | 该初始配置的校正记录 JSON。 |
| `created_at` | INTEGER | NOT NULL | 创建时刻，Unix 毫秒。 |
| `committed_at` | INTEGER | — | 提交时刻，Unix 毫秒；NULL 表示候选尚未提交。 |

### `route_snapshot`

实现：[component/routes.go](../../../internal/core/state/component/routes.go)。

| 字段 | SQLite 类型 | 约束与默认值 | 字段作用 |
| --- | --- | --- | --- |
| `generation_id` | TEXT | PK 1；外键 → `generation.generation_id`，删除级联 | 关联的组件代次 ID。 |
| `plugin_id` | TEXT | NOT NULL；外键 → `install.plugin_id` | 所属组件 ID；关联组件安装身份。 |
| `routes` | BLOB | NOT NULL | 按顺序保存的带长度前缀 Protobuf 路由描述。 |
| `route_hash` | BLOB | NOT NULL | 路由声明的稳定摘要，供内容一致性校验。 |
| `build_digest` | BLOB | NOT NULL | 程序包的构建摘要，供程序身份绑定和恢复校验。 |

### `plugin_state`

实现：[component/activation.go](../../../internal/core/state/component/activation.go)。

| 字段 | SQLite 类型 | 约束与默认值 | 字段作用 |
| --- | --- | --- | --- |
| `plugin_id` | TEXT | PK 1；外键 → `install.plugin_id` | 所属组件 ID；关联组件安装身份。 |
| `active_generation` | TEXT | 外键 → `generation.generation_id` | 当前已提交代次；NULL 表示尚无生效代次。 |
| `enabled` | INTEGER | NOT NULL；默认 `0` | 用户的启用意图，0/1 布尔值。 |
| `adapter_instances_restricted` | INTEGER | NOT NULL；默认 `0` | 实例访问是否收紧：0 允许全部；1 按 plugin_adapter_permission 名单，空名单拒绝全部。 |

### `plugin_runtime`

实现：[component/runtime.go](../../../internal/core/state/component/runtime.go)。

| 字段 | SQLite 类型 | 约束与默认值 | 字段作用 |
| --- | --- | --- | --- |
| `plugin_id` | TEXT | PK 1；外键 → `install.plugin_id` | 所属组件 ID；关联组件安装身份。 |
| `state` | TEXT | NOT NULL；CHECK 限定所列状态 | 运行状态：STOPPED、WAKING、ACTIVE、QUIESCING、SUSPENDED 或 FAILED。 |
| `reason` | TEXT | NOT NULL | 最近一次状态变化的原因。 |
| `changed_at` | DATETIME | NOT NULL | 最近一次状态变化时间，UTC time.Time。 |
| `last_wake_reason` | TEXT | NOT NULL | 最近一次实际唤醒原因；空串表示尚未唤醒。 |
| `last_wake_at` | DATETIME | NOT NULL | 最近一次实际唤醒时间；零时间表示尚未唤醒。 |
| `last_suspend_at` | DATETIME | NOT NULL | 最近一次实际休眠时间；零时间表示尚未休眠。 |

### `active_config`

实现：[component/config_revision.go](../../../internal/core/state/component/config_revision.go)。

| 字段 | SQLite 类型 | 约束与默认值 | 字段作用 |
| --- | --- | --- | --- |
| `plugin_id` | TEXT | PK 1；外键 → `install.plugin_id`，删除级联 | 所属组件 ID；关联组件安装身份。 |
| `generation_id` | TEXT | NOT NULL；外键 → `generation.generation_id` | 关联的组件代次 ID。 |
| `revision` | INTEGER | NOT NULL | 当前生效配置的修订号。 |
| `config_json` | TEXT | NOT NULL；默认 `'{}'` | 完整配置 JSON；秘密值保存为引用。 |
| `secret_paths` | TEXT | NOT NULL；默认 `'[]'` | 秘密字段路径的 JSON 数组。 |
| `corrections` | TEXT | NOT NULL；默认 `'[]'` | 配置校正记录的 JSON 数组。 |

### `pending_config`

实现：[component/pending.go](../../../internal/core/state/component/pending.go)。

| 字段 | SQLite 类型 | 约束与默认值 | 字段作用 |
| --- | --- | --- | --- |
| `plugin_id` | TEXT | PK 1；外键 → `install.plugin_id` | 所属组件 ID；关联组件安装身份。 |
| `base_generation` | TEXT | NOT NULL | 保存草稿时的 Active 代次；尚未激活时为空串。 |
| `config_json` | TEXT | NOT NULL | 完整配置 JSON；秘密值保存为引用。 |
| `updated_at` | INTEGER | NOT NULL | 草稿最后写入时间，Unix 毫秒。 |
| `base_revision` | INTEGER | NOT NULL；默认 `0` | 编辑或发布所依据的配置修订号。 |

### `config_operation`

实现：[component/config_revision.go](../../../internal/core/state/component/config_revision.go)。

| 字段 | SQLite 类型 | 约束与默认值 | 字段作用 |
| --- | --- | --- | --- |
| `operation_id` | TEXT | PK 1 | 全局唯一的配置操作 ID；重复请求复用原结果。 |
| `plugin_id` | TEXT | NOT NULL；外键 → `install.plugin_id`，删除级联 | 所属组件 ID；关联组件安装身份。 |
| `base_generation` | TEXT | NOT NULL | 编辑或发布所依据的代次 ID。 |
| `base_revision` | INTEGER | NOT NULL | 编辑或发布所依据的配置修订号。 |
| `revision` | INTEGER | NOT NULL | 该操作准备发布的目标修订号。 |
| `session_id` | TEXT | NOT NULL | 执行配置操作的原 Session 身份，用于核对确认结果。 |
| `state` | TEXT | NOT NULL | 操作状态：preparing、prepared、applying、restarting、applied、failed 或 unknown。 |
| `mode` | TEXT | NOT NULL | 配置应用方式：none、hot 或 restart；准备完成前可为空串。 |
| `config_json` | TEXT | NOT NULL | 完整配置 JSON；秘密值保存为引用。 |
| `secret_paths` | TEXT | NOT NULL | 秘密字段路径的 JSON 数组。 |
| `corrections` | TEXT | NOT NULL | 配置校正记录的 JSON 数组。 |
| `changed_paths` | TEXT | NOT NULL | 本次变化字段路径的 JSON 数组。 |
| `error_message` | TEXT | NOT NULL | 完整的原始操作错误。 |
| `public_error_message` | TEXT | NOT NULL | 操作发生时生成的脱敏错误，供管理响应使用。 |

### `journal`

实现：[component/journal.go](../../../internal/core/state/component/journal.go)。

| 字段 | SQLite 类型 | 约束与默认值 | 字段作用 |
| --- | --- | --- | --- |
| `op_id` | TEXT | PK 1 | 候选操作 ID。 |
| `plugin_id` | TEXT | NOT NULL；外键 → `install.plugin_id` | 所属组件 ID；关联组件安装身份。 |
| `kind` | TEXT | NOT NULL | 操作类型：first_install、reload、update 或 rollback。 |
| `expected_old` | TEXT | NOT NULL | 提交时预期的旧代次；首次激活可为空串。 |
| `new_generation` | TEXT | NOT NULL | 候选新代次 ID，在操作开始时分配。 |
| `phase` | TEXT | NOT NULL | 恢复阶段：started、stopped_old、candidate_ready、prepared、failed、cleaned 或 committed。 |
| `package_dir` | TEXT | NOT NULL | 本操作使用的不可变程序包目录。 |
| `database_path` | TEXT | NOT NULL | 候选受管数据库路径；NONE 后端为空串。 |
| `entrypoint` | TEXT | NOT NULL | 组件可执行入口路径。 |
| `version` | TEXT | NOT NULL | 组件程序版本。 |
| `publisher_key_id` | TEXT | NOT NULL | 本次候选程序的发布者指纹。 |
| `build_digest` | BLOB | NOT NULL | 程序包的构建摘要，供程序身份绑定和恢复校验。 |
| `session_id` | BLOB | NOT NULL | 候选 Session 身份字节；握手前为空 BLOB。 |
| `owns_package` | INTEGER | NOT NULL | 该程序包是否由本操作移入，决定失败时的清理归属。 |
| `was_running` | INTEGER | NOT NULL | 操作前组件是否在运行。 |
| `was_enabled` | INTEGER | NOT NULL | 操作前组件是否启用。 |
| `created_at` | INTEGER | NOT NULL | 创建时刻，Unix 毫秒。 |
| `updated_at` | INTEGER | NOT NULL | 最后更新时刻，Unix 毫秒。 |

### `secret`

实现：[component/secrets.go](../../../internal/core/state/component/secrets.go)。

| 字段 | SQLite 类型 | 约束与默认值 | 字段作用 |
| --- | --- | --- | --- |
| `ref_id` | TEXT | PK 1 | 秘密值版本的引用 ID。 |
| `plugin_id` | TEXT | NOT NULL；外键 → `install.plugin_id` | 所属组件 ID；关联组件安装身份。 |
| `value` | BLOB | NOT NULL | 秘密值原始字节；配置通过引用读取，数据库文件按受保护状态文件管理。 |
| `created_at` | INTEGER | NOT NULL | 创建时刻，Unix 毫秒。 |

### `generation_secret_path`

实现：[component/secrets.go](../../../internal/core/state/component/secrets.go)。

| 字段 | SQLite 类型 | 约束与默认值 | 字段作用 |
| --- | --- | --- | --- |
| `generation_id` | TEXT | PK 1；NOT NULL；外键 → `generation.generation_id` | 关联的组件代次 ID。 |
| `path` | TEXT | PK 2；NOT NULL | 代次初始配置中的秘密字段路径。 |

### `plugin_operation`

实现：[component/operations.go](../../../internal/core/state/component/operations.go)。

| 字段 | SQLite 类型 | 约束与默认值 | 字段作用 |
| --- | --- | --- | --- |
| `plugin_id` | TEXT | PK 1；NOT NULL | 动态操作所属组件 ID；此表通过组件生命周期显式清理。 |
| `name` | TEXT | PK 2；NOT NULL | 完整动态操作名，例如 agent/search 或 mcp/server/tool。 |
| `default_policy` | INTEGER | NOT NULL | 操作声明的默认权限策略，保存 ToolPolicy 枚举数值。 |
| `effect` | INTEGER | NOT NULL | 操作副作用类别，保存 ToolEffect 枚举数值。 |
| `updated_at` | TEXT | NOT NULL | 目录同步时间，UTC RFC3339Nano 文本。 |

### `plugin_adapter_permission`

实现：[component/adapter_access.go](../../../internal/core/state/component/adapter_access.go)。

| 字段 | SQLite 类型 | 约束与默认值 | 字段作用 |
| --- | --- | --- | --- |
| `plugin_id` | TEXT | PK 1；NOT NULL；外键 → `install.plugin_id` | 所属组件 ID；关联组件安装身份。 |
| `adapter_instance_id` | TEXT | PK 2；NOT NULL | 收紧模式下允许访问的 Adapter 实例 ID。 |

### `profile`

实现：[profile/profile.go](../../../internal/core/state/profile/profile.go)。

| 字段 | SQLite 类型 | 约束与默认值 | 字段作用 |
| --- | --- | --- | --- |
| `id` | TEXT | PK 1 | Profile ID；基础 Profile 固定为 default。 |
| `name` | TEXT | NOT NULL；UNIQUE | Profile 显示名称，同库唯一。 |
| `color` | TEXT | NOT NULL | Profile 界面颜色标识。 |
| `profile_seq` | INTEGER | NOT NULL；UNIQUE | 创建顺序，同库唯一。 |
| `platform_settings` | TEXT | NOT NULL；默认 `'{}'` | 平台覆盖 JSON；{} 和字段 null 表示继承；default 的平台值由 core_config.json 提供。 |
| `session_access_mode` | TEXT | NOT NULL；默认 `'all'`；CHECK all/allow/deny | 会话访问模式：all、allow 或 deny。 |
| `session_access_sessions` | TEXT | NOT NULL；默认 `'[]'` | 有序会话身份 JSON 数组，每项含 instance 与 session；allow 配合空数组拒绝全部会话。 |

### `profile_assignment`

实现：[profile/assignment.go](../../../internal/core/state/profile/assignment.go)。

| 字段 | SQLite 类型 | 约束与默认值 | 字段作用 |
| --- | --- | --- | --- |
| `instance` | TEXT | PK 1；NOT NULL | Adapter 实例 ID。 |
| `session` | TEXT | PK 2；NOT NULL | 完整 SID；空串表示该实例的缺省指定。 |
| `profile_id` | TEXT | NOT NULL；外键 → `profile.id`，删除级联 | 所属或被指定的 Profile ID。 |

### `profile_override`

实现：[profile/override.go](../../../internal/core/state/profile/override.go)。

| 字段 | SQLite 类型 | 约束与默认值 | 字段作用 |
| --- | --- | --- | --- |
| `profile_id` | TEXT | PK 1；NOT NULL；外键 → `profile.id`，删除级联 | 所属或被指定的 Profile ID。 |
| `plugin_id` | TEXT | PK 2；NOT NULL；外键 → `install.plugin_id`，删除级联 | 所属组件 ID；关联组件安装身份。 |
| `path` | TEXT | PK 3；NOT NULL | 组件配置中的被覆盖字段路径。 |
| `value` | TEXT | NOT NULL | 覆盖值的原始 JSON，包括暂时失效的字段。 |

### `profile_plugin`

实现：[profile/plugin.go](../../../internal/core/state/profile/plugin.go)。

| 字段 | SQLite 类型 | 约束与默认值 | 字段作用 |
| --- | --- | --- | --- |
| `profile_id` | TEXT | PK 1；NOT NULL；外键 → `profile.id`，删除级联 | 所属或被指定的 Profile ID。 |
| `plugin_id` | TEXT | PK 2；NOT NULL；外键 → `install.plugin_id`，删除级联 | 所属组件 ID；关联组件安装身份。 |
| `enabled` | INTEGER | NOT NULL | 该 Profile 内组件是否启用；缺少记录时按启用处理。 |

### `profile_tool`

实现：[profile/tool.go](../../../internal/core/state/profile/tool.go)。

| 字段 | SQLite 类型 | 约束与默认值 | 字段作用 |
| --- | --- | --- | --- |
| `profile_id` | TEXT | PK 1；NOT NULL；外键 → `profile.id`，删除级联 | 所属或被指定的 Profile ID。 |
| `plugin_id` | TEXT | PK 2；NOT NULL；外键 → `install.plugin_id`，删除级联 | 所属组件 ID；关联组件安装身份。 |
| `name` | TEXT | PK 3；NOT NULL | 工具或确认操作的名称。 |
| `operation` | INTEGER | PK 4；NOT NULL | 0 表示工具，1 表示确认操作。 |
| `policy` | TEXT | NOT NULL | 显式策略 allow、confirm 或 deny；设置 inherit 时删除覆盖记录。 |

### `chat`

实现：[chat/directory.go](../../../internal/core/state/chat/directory.go)。

| 字段 | SQLite 类型 | 约束与默认值 | 字段作用 |
| --- | --- | --- | --- |
| `adapter_id` | TEXT | NOT NULL | 平台 Adapter 类型标识。 |
| `chat_id` | TEXT | PK 2；NOT NULL | 带会话类型前缀的会话 ID。 |
| `chat_type` | TEXT | NOT NULL | 会话类型：private、group、channel 或 other。 |
| `title` | TEXT | NOT NULL | 最近观察到的会话标题。 |
| `instance_id` | TEXT | PK 1；NOT NULL | Adapter 实例 ID。 |
| `first_seen` | INTEGER | NOT NULL | 首次观察时刻，Unix 毫秒。 |
| `last_seen` | INTEGER | NOT NULL | 最后观察时刻，Unix 毫秒。 |

### `adapter_cursor`

实现：[chat/cursor.go](../../../internal/core/state/chat/cursor.go)。

| 字段 | SQLite 类型 | 约束与默认值 | 字段作用 |
| --- | --- | --- | --- |
| `instance_id` | TEXT | PK 1 | Adapter 实例 ID。 |
| `plugin_id` | TEXT | NOT NULL；外键 → `install.plugin_id` | 所属组件 ID；关联组件安装身份。 |
| `cursor` | BLOB | NOT NULL | Adapter 定义的不透明接收游标字节。 |
| `updated_at` | INTEGER | NOT NULL | 最后更新时刻，Unix 毫秒。 |

### `command_menu_account`

实现：[chat/command_menu.go](../../../internal/core/state/chat/command_menu.go)。

| 字段 | SQLite 类型 | 约束与默认值 | 字段作用 |
| --- | --- | --- | --- |
| `id` | TEXT | PK 1；NOT NULL | 由 Adapter ID 和账号 ID 顺序编码成 JSON 的稳定主键。 |
| `adapter_id` | TEXT | NOT NULL | 平台 Adapter 类型标识。 |
| `account_id` | TEXT | NOT NULL | 平台账号 ID。 |
| `mode` | TEXT | NOT NULL | 已接纳的菜单管理模式，auto 或 manual。 |
| `ready` | INTEGER | NOT NULL | 该账号的菜单同步是否已完成。 |
| `last_error` | TEXT | NOT NULL | 最近一次菜单同步错误。 |
| `clear_automatic` | INTEGER | NOT NULL | 转为手动模式时是否清理原自动菜单，重入后继续执行该决定。 |

### `command_menu_chat`

实现：[chat/command_menu.go](../../../internal/core/state/chat/command_menu.go)。

| 字段 | SQLite 类型 | 约束与默认值 | 字段作用 |
| --- | --- | --- | --- |
| `id` | TEXT | PK 1；NOT NULL | 由 Adapter、账号和聊天 ID 顺序编码成 JSON 的稳定主键。 |
| `adapter_id` | TEXT | NOT NULL | 平台 Adapter 类型标识。 |
| `account_id` | TEXT | NOT NULL | 平台账号 ID。 |
| `chat_id` | TEXT | NOT NULL | 带会话类型前缀的会话 ID。 |
| `active` | INTEGER | NOT NULL | 账号是否仍在该聊天中；离开记录保留供重入恢复。 |

### `command_menu_position`

实现：[chat/command_menu.go](../../../internal/core/state/chat/command_menu.go)。

| 字段 | SQLite 类型 | 约束与默认值 | 字段作用 |
| --- | --- | --- | --- |
| `id` | TEXT | PK 1；NOT NULL | 由完整有序位置字段生成的 JSON 主键，精确区分空语言和空成员位置。 |
| `adapter_id` | TEXT | NOT NULL | 平台 Adapter 类型标识。 |
| `account_id` | TEXT | NOT NULL | 平台账号 ID。 |
| `scope` | TEXT | NOT NULL | 平台菜单作用域。 |
| `chat_id` | TEXT | NOT NULL | 菜单位置的聊天 ID；全局等作用域可为空串。 |
| `user_id` | TEXT | NOT NULL | 菜单位置的成员 ID；非成员作用域可为空串。 |
| `language_code` | TEXT | NOT NULL | 菜单语言代码；空串表示默认语言位置。 |
| `mode` | TEXT | NOT NULL | 最后成功写入的菜单管理模式。 |
| `owner_plugin_id` | TEXT | NOT NULL | 最后成功写入该整份菜单的组件 ID。 |

### `command_policy`

实现：[policy/command.go](../../../internal/core/state/policy/command.go)。

| 字段 | SQLite 类型 | 约束与默认值 | 字段作用 |
| --- | --- | --- | --- |
| `plugin_id` | TEXT | PK 1；NOT NULL；外键 → `install.plugin_id` | 所属组件 ID；关联组件安装身份。 |
| `scope` | TEXT | PK 2；NOT NULL | 策略服务编码的组件或命令作用域。 |
| `permissions` | TEXT | — | 权限名 JSON 数组；NULL 表示继承，[] 表示显式空列表。 |
| `enabled` | INTEGER | — | 可空启用覆盖；NULL 表示继承，0/1 为显式关闭/开启。 |
| `names` | TEXT | — | 命令路径列表 JSON；第一项为主名，其余为别名，NULL 表示无命名覆盖。 |

### `global_deny`

实现：[policy/command.go](../../../internal/core/state/policy/command.go)。

| 字段 | SQLite 类型 | 约束与默认值 | 字段作用 |
| --- | --- | --- | --- |
| `kind` | TEXT | PK 1；NOT NULL | 禁止对象类型，由策略服务校验。 |
| `adapter_id` | TEXT | PK 2；NOT NULL | 平台 Adapter 类型标识。 |
| `subject_id` | TEXT | PK 3；NOT NULL | 被禁止的用户或会话身份。 |

### `tool_policy`

实现：[policy/tool.go](../../../internal/core/state/policy/tool.go)。

| 字段 | SQLite 类型 | 约束与默认值 | 字段作用 |
| --- | --- | --- | --- |
| `plugin_id` | TEXT | PK 1；NOT NULL；外键 → `install.plugin_id` | 所属组件 ID；关联组件安装身份。 |
| `service_name` | TEXT | PK 2；NOT NULL | 工具或完整操作的策略键名称。 |
| `policy` | INTEGER | NOT NULL | 显式权限策略，保存 ToolPolicy 枚举数值；未指定时删除覆盖。 |

### `conversation_entry`

实现：[conversation/entries.go](../../../internal/core/state/conversation/entries.go)。

| 字段 | SQLite 类型 | 约束与默认值 | 字段作用 |
| --- | --- | --- | --- |
| `plugin_id` | TEXT | PK 1；NOT NULL；外键 → `install.plugin_id` | 所属组件 ID；关联组件安装身份。 |
| `conversation_key` | TEXT | PK 2；NOT NULL | 组件自行选择的会话键。 |
| `seq` | INTEGER | PK 3；NOT NULL | 该组件会话内递增的条目序号。 |
| `entry_json` | TEXT | NOT NULL | 组件提交的原始会话条目 JSON。 |
| `created_at` | INTEGER | NOT NULL | 创建时刻，Unix 毫秒。 |

### `button_token`

实现：[button/tokens.go](../../../internal/core/state/button/tokens.go)。

| 字段 | SQLite 类型 | 约束与默认值 | 字段作用 |
| --- | --- | --- | --- |
| `token` | TEXT | PK 1 | 按钮携带的查找 token。 |
| `purpose` | TEXT | NOT NULL；CHECK plugin/confirm | plugin 表示插件动作，confirm 表示 Core 确认记录。 |
| `plugin_id` | TEXT | NOT NULL；外键 → `install.plugin_id` | 所属组件 ID；关联组件安装身份。 |
| `route_id` | TEXT | NOT NULL | 按钮指向的路由 ID。 |
| `action_id` | TEXT | NOT NULL | 按钮动作 ID。 |
| `action_schema_version` | INTEGER | NOT NULL | 按钮动作载荷的 Schema 版本。 |
| `generation_id` | TEXT | NOT NULL；外键 → `generation.generation_id` | 关联的组件代次 ID。 |
| `adapter_id` | TEXT | NOT NULL | 平台 Adapter 类型标识。 |
| `instance_id` | TEXT | NOT NULL | Adapter 实例 ID。 |
| `account_id` | TEXT | NOT NULL | 平台账号 ID。 |
| `chat_id` | TEXT | NOT NULL | 带会话类型前缀的会话 ID。 |
| `thread_id` | TEXT | NOT NULL | 话题 ID；空串表示无话题。 |
| `value` | TEXT | NOT NULL | plugin 用途保存插件 JSON 值，confirm 用途保存确认记录 ID。 |
| `expires_at` | INTEGER | NOT NULL | 固定到期时刻，Unix 毫秒。 |

### `scheduled_job`

实现：[schedule/jobs.go](../../../internal/core/state/schedule/jobs.go)。

| 字段 | SQLite 类型 | 约束与默认值 | 字段作用 |
| --- | --- | --- | --- |
| `plugin_id` | TEXT | PK 1；NOT NULL；外键 → `install.plugin_id` | 所属组件 ID；关联组件安装身份。 |
| `job_id` | TEXT | PK 2；NOT NULL | 静态调度作业的稳定 ID。 |
| `anchor` | INTEGER | NOT NULL | interval 计时起点，Unix 纳秒；cron 作业为 0。 |
| `interval` | INTEGER | NOT NULL | 间隔时长，纳秒；cron 作业为 0。 |
| `paused` | INTEGER | NOT NULL | 静态作业是否暂停。 |

### `dynamic_task`

实现：[schedule/tasks.go](../../../internal/core/state/schedule/tasks.go)。

| 字段 | SQLite 类型 | 约束与默认值 | 字段作用 |
| --- | --- | --- | --- |
| `plugin_id` | TEXT | PK 1；NOT NULL；外键 → `install.plugin_id` | 所属组件 ID；关联组件安装身份。 |
| `name` | TEXT | PK 2；NOT NULL | 已声明的动态任务名称。 |
| `key` | TEXT | PK 3；NOT NULL | 同一任务定义下的实例键。 |
| `at` | INTEGER | NOT NULL | 一次性触发时刻，Unix 毫秒；周期任务为 0。 |
| `interval` | INTEGER | NOT NULL | 固定间隔时长，纳秒；其他触发方式为 0。 |
| `cron` | TEXT | NOT NULL | cron 表达式；其他触发方式为空串。 |
| `timezone` | TEXT | NOT NULL | cron 的时区设置。 |
| `payload_json` | TEXT | NOT NULL | 任务实例载荷 JSON。 |
| `anchor` | INTEGER | NOT NULL | 固定间隔任务起点，Unix 纳秒；未设置时为 0。 |
| `created_at` | INTEGER | NOT NULL | 创建或替换实例的时刻，Unix 纳秒。 |

### `admin_credential`

实现：[admin/admin.go](../../../internal/core/state/admin/admin.go)。

| 字段 | SQLite 类型 | 约束与默认值 | 字段作用 |
| --- | --- | --- | --- |
| `id` | INTEGER | PK 1；CHECK = 1 | 唯一凭据记录键，固定为 1。 |
| `token_sha256` | BLOB | NOT NULL | 管理员 token 的摘要字节。 |
| `auth_generation` | INTEGER | NOT NULL | 认证代次，供凭据变更后撤销旧会话。 |
| `updated_at` | INTEGER | NOT NULL | 最后更新时刻，Unix 毫秒。 |

### `admin_session`

实现：[admin/admin.go](../../../internal/core/state/admin/admin.go)。

| 字段 | SQLite 类型 | 约束与默认值 | 字段作用 |
| --- | --- | --- | --- |
| `session_id` | TEXT | PK 1 | 管理员登录会话 ID。 |
| `csrf_token` | TEXT | NOT NULL | 会话绑定的 CSRF 凭据。 |
| `auth_generation` | INTEGER | NOT NULL | 认证代次，供凭据变更后撤销旧会话。 |
| `expires_at` | INTEGER | NOT NULL | 固定到期时刻，Unix 毫秒。 |

## 关联阅读

- [状态归属](state-ownership.md)：持久状态所有者、跨表事务及其他数据库位置。
- [运行中的配置发布](config-publish.md)：生效配置、Pending、配置操作与代次初始配置的配合。
- [状态、代次与更新](../concepts/state-generations.md)：候选提交、失败恢复及回滚行为。
- [日志摘要与详情](../reference/management/logs.md)：独立追踪库 `logs/trace.sqlite` 的使用入口。

插件受管数据库及其 KV 表由插件和 SDK 管理，位置与职责见[状态归属](state-ownership.md)。
