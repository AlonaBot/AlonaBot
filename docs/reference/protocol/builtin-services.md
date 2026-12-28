# 内置固定服务

本页说明 Core 内置的平台命令菜单、命令目录、平台动作、工具与渲染设置固定服务的消息、字段、调用条件与就绪事件，面向实现菜单同步与平台动作的 Adapter 作者、实现工具调用链与渲染客户端的维护者及 Agent 作者。
更新时机：菜单服务、命令目录、平台动作目标规则、工具路由与工具固定服务、`core.render.settings` 的载荷、字段、门禁或调用条件变化时。

通用的服务调用、发现与流式规则见[服务调用与流式传输](services.md)。固定服务名在 [wire 服务表](../../../internal/shared/wire/services.go) 定义。

## 命令菜单

Core、插件与 Adapter 之间通过下列服务、消息与事件同步平台命令菜单。SDK 用法见[命令菜单](https://alonabot.github.io/docs/tutorial/commands#平台命令菜单)。

### 菜单服务与配置

Core→Adapter 的 `adapter.command.menu` 执行 set/get/delete；插件→Core 的 `core.command.menu` 执行 set/get/delete/status/sync，省略实例时取在途父调用的可信实例。两者使用 schema_version=1。

`AdapterInstanceStartResponse.command_menu` 为可选消息，缺失时沿用 `adapter.commands.sync`；其 `CommandMenuConfig` 声明是否自动同步命令（`auto_sync_commands`）以及停用时是否清除命令（`clear_commands_on_disable`）。

`CommandSpec.menu` 缺省 false。

### 共用消息

两个菜单服务共用 `CommandMenuRequest`、`CommandMenuResponse` 等消息，字段见 [adapter.proto](../../../contracts/proto/alonabot/v1/adapter.proto)。scope 类型为 default/chat/chat_administrators/chat_member，插件只开放后三种。非空 `chat_id` 使用 `类型:会话ID`，话题不进入 scope。

### 菜单发布条件

自动菜单只收录登记了 `Menu()` 的静态路径命令，登记了动态可用性（`AvailableWhen`）的命令即使登记了 `Menu()` 也跳过。Core 使用生效的主名称，要求它只有一个词、由 1 至 32 个小写 ASCII 字母、数字或下划线组成，且在命令索引中胜出；不符合的命令（例如中文名）不进入菜单，仍可正常调用；管理员改名后按同一条件重新判断。发布还取决于会话是否启用 `/` 前缀、命令和会话的权限策略、Profile 是否启用、Adapter 实例准入，以及平台是否支持菜单同步。

### 事件载荷

`EventPayload.kind` 包含 `command_menu_ready`，载荷携带 Adapter、实例、账号与 chat_id。Core 定向发送 `bot.command_menu_ready`，空 chat_id 表示实例手动就绪，非空为类型化聊天 ID，表示聊天可用。

Adapter 上报标准事件仍沿用原白名单。定义见 [Adapter 协议](../../../contracts/proto/alonabot/v1/adapter.proto)、[路由](../../../contracts/proto/alonabot/v1/route.proto)与[消息](../../../contracts/proto/alonabot/v1/message.proto)，生命周期与准入见[命令菜单](https://alonabot.github.io/docs/tutorial/commands#平台命令菜单)。

## 命令目录

插件经 `core.command.list` 查询当前 Actor 在当前会话可用的命令。Core 先按胜出的路径、Profile 和静态权限筛选，再经 `sdk.command.availability` 按组件批量执行各命令登记的 `AvailableWhen` 判断。路由的 Rule 只在派发时过滤事件，不影响目录。判断返回不可用时隐藏主名及别名，原冲突归属保持不变；任一判断出错时整个目录查询返回错误；判断中再查询目录会触发循环错误。

派发时，主名和别名都在绑定参数前重新判断，不可用或出错时跳过 Handler。

## 平台动作与发现

插件经 `core.adapter.discover` 查询一个目标实例，提交 `AdapterDiscoverRequest`，取得 `AdapterDiscoverResponse`，字段见 [adapter.proto](../../../contracts/proto/alonabot/v1/adapter.proto)。`to` 与 `adapter_instance_id` 互斥；都省略时使用可信父调用目标。会话目标校验会话与发送准入，账号目标校验实例访问。

目录提供当前实例的动作、消息格式、事件和权限。同名动作和扩展格式按名称及版本查找。动作的定义、实例支持、目标可用性是三个不同信息；无法在不调用平台时判明的目标可用性为未知。Agent 的拒绝项不进入目录，确认项返回确认策略。账号更换或实例代次变更时重新发现，不能继续沿用旧 SDK 客户端的登记代次。

执行经 `core.action`，Core 校验后经 `adapter.action` 提交。选择显式会话时，绑定客户端按动作范围决定平台请求是否需要会话参数；同一账号动作仍先核对原显式目标的准入。只选择实例会拒绝缺少会话的聊天动作。Core 在执行前校验名称、版本、参数、会话、账号身份与实例代次，且不会在出站 Hook 中执行平台动作。Agent 另检查当前 Profile 动作策略与动作声明的 `permission`；没有策略覆盖时，`effect` 为 `READ_ONLY` 的动作允许，其余动作拒绝。`permission` 只接受用户条件，省略时不限制用户；确认在可信父调用中完成，调用端不能自行声明已确认。平台返回的 JSON 原文可以与安全错误同时返回。

## 工具服务

工具路由的注册、提供方调用、确认字段与工具固定服务如下。管理端的策略覆盖见[工具与托管操作策略](../management/conversations/policies.md#工具与托管操作策略)。

### 工具路由

工具通过 `ROUTE_KIND_TOOL` 注册。`RouteDescriptor.tool` 携带名称、说明、缺省策略、副作用、访问范围及允许名单、重入开关和对象输入 Schema；输入输出 Schema ID 和版本沿用 `RouteDescriptor` 的公共字段，见 [route.proto](../../../contracts/proto/alonabot/v1/route.proto)。

工具独占 `tool.<name>` 路由，普通 RPC 使用 `svc.<name>`，二者可以使用相同短名。工具的持久身份为 `plugin_id/name`。`ServiceSpec` 已删除的 `tool` 字段保留为 reserved。

### 提供方调用

Core 向提供方发送 `tool.<name>` 请求，Envelope 使用 Protobuf 编码、`alonabot.tool_invocation.v1` 和版本 1。[`ToolInvocation`](../../../contracts/proto/alonabot/v1/invocation.proto) 携带工具路由 ID、可信调用上下文、输入 Schema ID 和版本、原始 JSON 参数及直接调用方插件 ID。

提供方用声明的输出 Schema ID 和版本回复 JSON。有效结果可以与业务错误同帧返回。

### 工具确认

`sdk/tool.RequireConfirmation` 设置 `ToolConfirmRequest.require_confirmation`，使 allow 策略同样进入可信 Actor 的确认链；deny 仍优先。`tool.Authorize` 按操作策略决定是否进入确认链。

### 工具固定服务

工具固定服务使用下列 Protobuf 请求与响应，Schema 版本均为 1。字段编号与载荷定义见 [tool.proto](../../../contracts/proto/alonabot/v1/tool.proto)。

| 固定服务 | 请求 → 响应 | 父调用 |
| --- | --- | --- |
| `core.tool.list` | `ToolListRequest` → `ToolListResponse` | 可选 |
| `core.tool.invoke` | `ToolInvokeRequest` → `ToolInvokeResponse` | 必须活跃 |
| `core.tool.terminate` | `ToolTerminateRequest` → `ToolTerminateResponse` | 直接父调用须为活跃的工具回调 |
| `core.tool.confirm` | `ToolConfirmRequest` → `ToolConfirmResponse` | 必须活跃 |
| `core.tool.sync_operations` | `ToolSyncOperationsRequest` → `ToolSyncOperationsResponse` | 可选，调用来自当前已绑定 Session |
| `core.tool.operation_policies` | `ToolOperationPoliciesRequest` → `ToolOperationPoliciesResponse` | 可选，后台使用 `default` |

`ToolInvokeResponse.deliveries` 由 Core 填写，列出工具及其派生调用在返回前通过 `core.send` 完成的平台发送，没有发送时省略，顺序不作保证。工具返回错误时，响应载荷仍携带已有回执。回执覆盖所有目标会话及被拒绝、结果未知的发送，调用方按 `target` 和 `status` 判断。调用方先取消或超时，就收不到本次响应及其中的回执。未携带父调用的独立发送、编辑、平台动作和工具返回后完成的发送不计入。

`core.tool.terminate` 的请求和响应均为空消息。工具回调可重复请求，Core 仅在该工具成功返回时设置 `ToolInvokeResponse.terminate = true`。内层工具的结束请求只影响自身。普通服务（包括工具派生的服务）、事件、延续、缺少父调用或工具已返回时，服务返回 `FAILED_PRECONDITION`。

发送图片等已直接交付结果的工具可调用 `ToolContext.Terminate()`。查询工具应留给模型解读结果。调用方决定是否结束本轮。官方 Agent 在同批仍有工具未请求结束或有待处理的追补输入时继续请求模型。插件直接调用 `tool.Invoke` 时，通过 `result.Terminate` 读取请求。

`core.tool.list` 不返回策略为 DENY 的工具。同步只替换认证插件自己的声明，空列表撤回声明；尚未声明的托管操作在没有覆盖时按 ALLOW 处理。操作名在列表内唯一，默认策略允许 ALLOW 或 CONFIRM，省略时为 ALLOW。查询按操作名排序，含 DENY，配置文件取自 Core 恢复的可信父附件。

## 渲染设置

组件经固定服务 `core.render.settings` 读取 Core 保存的渲染服务设置。管理端的设置方式见[渲染服务设置](../management/access/settings.md#渲染服务设置)。

### 请求与响应

`core.render.settings` 接受已就绪组件的无载荷请求，允许沿在途父调用发起，也允许后台根调用。成功载荷使用 JSON schema ID `alonabot.render.settings.v1`、版本 1，包含布尔值 `enabled` 和字符串 `endpoint`、`token`。关闭时两个字符串均为空，磁盘设置保留。旧载荷省略开关时 SDK 沿用地址判断，空地址返回 `render.Unconfigured`。请求走固定服务门禁并拒绝管理调试身份。

### 兼容与凭据

该服务沿用现有协议协商，不提供该服务的 Core 返回 `NOT_FOUND`。凭据载荷留在经过认证的组件 Session，图片和素材沿组件到渲染服务的 HTTP 传输。
