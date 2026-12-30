# 内置固定服务

本页说明 Core 内置服务的调用条件与行为，面向实现 SDK、Adapter 或 Agent 的维护者。
更新时机：命令菜单、命令目录、平台动作、工具或渲染设置的服务行为变化时。

服务名定义在 [wire 服务表](../../../internal/shared/wire/services.go)，通用的调用规则见[服务调用与流式传输](services.md)。

## 命令菜单

Core 把命令同步到聊天平台的菜单。插件声明和管理菜单的写法见[平台命令菜单](https://alonabot.github.io/docs/tutorial/commands#平台命令菜单)，消息见 [adapter.proto](../../../contracts/proto/alonabot/v1/adapter.proto)。

### 菜单服务与配置

| 服务 | 方向 | 操作 |
| --- | --- | --- |
| `adapter.command.menu` | Core → Adapter | `set`、`get`、`delete` |
| `core.command.menu` | 插件 → Core | `set`、`get`、`delete`、`status`、`sync` |

插件没有指定实例时，Core 使用触发本次调用的实例。

Adapter 在 `AdapterInstanceStartResponse.command_menu` 中声明支持按聊天管理菜单，以及是否自动同步、改为手动管理时是否清空原有菜单。没有这个字段时，Core 改用只有一份账号菜单的 `adapter.commands.sync`。

菜单位置分为 `default`、`chat`、`chat_administrators` 和 `chat_member`，插件不能修改 `default`。`chat_id` 的格式为 `类型:会话ID`，同一聊天的各话题共用菜单。

### 菜单发布条件

自动同步的菜单只收录满足以下全部条件的命令：

- 命令声明了 `Menu()`，按路径匹配，没有声明 `AvailableWhen`。
- 生效的主名称只有一个词，由 1～32 个小写 ASCII 字母、数字或下划线组成，并且没有被其他命令占用。
- 会话启用了 `/` 前缀，配置文件启用了该插件，插件可以使用这个 Adapter 实例。
- 命令已启用，普通用户有权使用。

不符合条件的命令仍可正常调用。管理员改名后，按新名称重新判断。

### 菜单就绪事件

实例由插件手动管理菜单时，Core 用 `bot.command_menu_ready` 通知插件可以写入。自动同步的实例不发送这个事件。`chat_id` 为空表示账号已就绪，不为空表示这个聊天可用。

事件只发给订阅了它且有权管理该菜单的插件。插件晚启动、重新获得权限或出现新聊天时会补发。

## 命令目录

`core.command.list` 返回当前用户在当前会话中可用的命令，必须在处理调用时查询。

1. Core 按生效名称、配置文件和静态权限筛选。
2. 声明了 `AvailableWhen` 的命令，再由所属组件通过 `sdk.command.availability` 判断。

- 判断为不可用的命令连同别名一起隐藏，占用的名称不会让给其他命令。
- 任何一次判断出错时，整个查询返回错误。
- 在判断过程中再次查询目录会返回 `CALL_CYCLE`。
- 命令的 `Rule` 只在处理消息时生效，不影响目录。

实际执行命令时，Core 在解析参数前重新判断一次，不可用或出错时跳过 Handler。

## 平台动作与发现

平台动作是 Adapter 声明的平台专有操作，例如禁言。请求与响应见 [adapter.proto](../../../contracts/proto/alonabot/v1/adapter.proto)。

### 发现

`core.adapter.discover` 查询一个目标支持的动作、消息格式、事件和权限。目标可以是会话（`to`）或账号（`adapter_instance_id`），不能同时指定；都省略时使用父调用的目标。

每个动作分别说明三件事：

| 信息 | 含义 |
| --- | --- |
| `declaration` | 动作的名称、版本、参数与权限 |
| `support` | 当前实例是否实现了它 |
| `availability` | 是否适用于这个目标。只有调用平台才能知道时，保留为未指定 |

发现结果属于当前登记的实例。账号更换或实例重启后要重新查询，继续使用旧结果的动作返回 `UNAVAILABLE`。

### 执行

`core.action` 执行动作，Core 检查通过后经 `adapter.action` 交给 Adapter。

- **检查内容**：名称、版本、参数、会话、账号和实例。需要用户确认时，确认后再检查一次实例和权限。
- **目标**：聊天动作必须有会话。账号动作通过会话选择账号时，仍要检查该会话的权限。
- **出站 Hook** 中不能发现或执行平台动作，返回 `FAILED_PRECONDITION`。
- **不重试**：Core 不自动重试。平台返回的 JSON 可以与错误同时返回。

### Agent 的额外限制

以下限制只对 Agent 生效：

- 处理聊天事件时，只能操作触发事件的那个 Adapter 实例。
- 被拒绝的动作不出现在发现结果中，需要确认的动作会标明。
- 执行前按工具策略检查，缺省只允许只读动作，规则见[平台动作的 Agent 策略](../management/conversations/policies.md#平台动作的-agent-策略)。

## 工具服务

注册和调用工具的写法见 [AI 工具](https://alonabot.github.io/docs/advanced/tools)，管理端的策略见[工具与托管操作策略](../management/conversations/policies.md#工具与托管操作策略)，消息见 [tool.proto](../../../contracts/proto/alonabot/v1/tool.proto)。

### 工具路由

工具注册为 `ROUTE_KIND_TOOL` 路由，路由 ID 为 `tool.<name>`，完整名称为 `plugin_id/name`。普通服务的路由 ID 为 `svc.<name>`，因此工具与服务可以同名。

访问条件写在 `RouteDescriptor.permission` 中，规则见[访问权限](services.md#访问权限)。

Core 用 `ToolInvocation` 调用提供方，其中包含可信上下文、JSON 参数原文和直接调用方的 ID。提供方按声明的输出 Schema 返回 JSON，结果可以与错误同时返回。

### 工具固定服务

| 固定服务 | 作用 | 父调用 |
| --- | --- | --- |
| `core.tool.list` | 列出可以调用的工具 | 可选 |
| `core.tool.invoke` | 调用工具 | 必须 |
| `core.tool.terminate` | 请求在工具成功后结束本轮 | 必须是工具回调 |
| `core.tool.confirm` | 按策略检查组件自己的操作，需要时请用户确认 | 必须 |
| `core.tool.sync_operations` | 声明组件自己的操作 | 可选 |
| `core.tool.operation_policies` | 查询这些操作的生效策略 | 可选，省略时使用 `default` 配置文件 |

**列出工具**：结果不含策略为拒绝的工具。

**调用工具**：依次检查调用方条件、策略、参数、用户权限和用户确认，全部通过后才唤醒休眠的提供方。调用方条件不满足时返回 `NOT_FOUND`，不透露工具是否存在。

**声明操作**：每次提交替换组件自己的整份声明，空列表表示全部撤回。操作名不能重复，缺省策略只能是允许或确认。没有声明也没有覆盖的操作按允许处理。

**查询操作策略**：按操作名排序，包含策略为拒绝的操作。

### 工具确认

`deny` 直接阻止，`allow` 直接执行，`confirm` 默认请用户确认。当前已激活的 Agent 可在 `ToolInvokeRequest`、`ToolConfirmRequest` 或 `ActionRequest` 的 `approved_by_model` 中提交批准本次调用的模型配置名。Core 核对调用身份、权限和策略，普通插件无权代批。`ToolConfirmRequest.require_confirmation` 强制人工确认，即使策略允许或请求携带模型名也生效。

Telegram 使用允许和拒绝按钮。OneBot 11 缺少按钮能力时，发起人在原实例的原会话和话题发送纯文本 `允许 编号` 或 `拒绝 编号`，也支持 `Allow` 和 `Deny`。编号随提示签发，首次有效决定、超时或父调用失效后作废。管理端与聊天共用同一条待确认记录。

确认消息发给父调用中的用户。没有可信用户或会话时返回 `PERMISSION_DENIED`。

### 发送回执

`ToolInvokeResponse.deliveries` 列出工具在返回之前发出的消息，包括工具调用其他服务时发出的消息。

- 包含所有会话，也包含被拒绝和结果未知的发送，调用方按 `target` 和 `status` 区分。
- 顺序不固定。工具出错时仍会返回。
- 不包含编辑、平台动作、没有携带父调用的发送，以及工具返回之后的发送。
- 调用方先取消或超时时，收不到回执。

### 结束本轮

工具成功返回后，Core 才把结束请求写入 `ToolInvokeResponse.terminate`。工具可以重复请求；内层工具的请求只影响它自己。在工具回调之外请求返回 `FAILED_PRECONDITION`。

是否结束由调用方决定。官方 Agent 在同一批工具全部请求结束，且没有待处理的追加输入时，才结束本轮。

## 渲染设置

组件用 `core.render.settings` 读取渲染服务的开关、地址和令牌，再直接请求渲染服务。管理端的设置见[渲染服务](../management/access/render.md)。

- 请求没有载荷，可以在后台发起，管理端的调试调用会被拒绝。
- 渲染关闭时，地址和令牌返回空字符串，已保存的设置不变。
- 返回内容含有令牌，不能写入日志。
- 不支持该服务的旧版 Core 返回 `NOT_FOUND`。
