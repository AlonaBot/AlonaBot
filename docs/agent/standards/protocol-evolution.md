# 协议与会话行为

组件协议版本 **2.0** 与产品版本独立。当前消息类型与字段号由 [contracts/proto/alonabot/v1](../../../contracts/proto/alonabot/v1) 定义，[wire 运行时](../../../internal/wire) 实现分帧与 Session 调用。修改 `.proto` 源文件后重新生成 Go 产物。保留已发布的字段号与枚举值；删除的名称和编号须 reserved，已有字段类型保持兼容。[协议编号检查](../../../contracts/wirespec_test.go) 保护这些标识。

## 主版本检查

认证后的旧主版本握手返回 `FAILED_PRECONDITION: protocol major version mismatch`，拒绝帧采用对端主版本以供旧 SDK 解码；已建立 Session 的主版本校验保持严格。扩展资源按定义 Schema 的 `x-alonabot-resource` 注解处理，Core 和所有组件须配套构建。

## 打包

打包从目标构建所用 SDK 的 `sdkOffer` 提取主版本和必需能力。Core 在进程启动和读取路由快照前校验包清单的声明，Session 握手继续核对双方实际支持的版本与能力。升级及拒绝行为见[组件协议与升级](../reference/management/installation.md#组件协议与升级)。

## 分帧

TCP 与 stdio 均使用四字节无符号大端长度，后接 Protobuf Envelope。长度不含前缀，须为 1～4,194,304 字节。零长度、超限、截断或无法解码的帧使 Session 失败，读取端不猜测下一帧边界。每条连接只有一个 writer。Core 持有回环 TCP listener（`127.0.0.1:0`）直到结束。

## Session 认证与凭据

每次启动组件创建新 Session 与 32 字节 secret；认证恒时核对 secret，并核对身份、digest 和协议版本。stdio 的 stdin/stdout 传输协议帧，stderr 输出日志。Bootstrap 中的秘密、配置、数据库及 HTTP 凭据须留在日志之外。

## 保留的帧编号

`Heartbeat` 消息的编号 12 和名称 `FRAME_KIND_HEARTBEAT` 在 `FrameKind` 中保留。

## 激活顺序

激活顺序为 HELLO → HELLO_ACK/Bootstrap → REGISTER → PREPARED → ACTIVATE → OnReady → ACTIVATED，激活后才开始普通业务调用。SDK 写完 ACTIVATED 并打开本地业务门禁后异步执行 `OnActivated`，停止或断链时取消其 context，在现有停止截止内等待回调返回。

## 版本与能力协商

协议 major 必须相同，协商 minor 取双方支持的较小值；required capabilities 必须双方支持，`http_listener` 版本为 1。注册与生命周期载荷见 [control.proto](../../../contracts/proto/alonabot/v1/control.proto) 和 [route.proto](../../../contracts/proto/alonabot/v1/route.proto)。

## 渲染服务设置

`core.render.settings` 接受已就绪组件的无载荷请求，允许沿在途父调用发起，也允许后台根调用。成功载荷使用 JSON schema ID `alonabot.render.settings.v1`、版本 1，包含 `endpoint` 与 `token` 两个字符串。请求走固定服务门禁并拒绝管理调试身份。

该服务沿用现有协议协商，旧 Core 返回 `NOT_FOUND`。凭据载荷留在经过认证的组件 Session，图片和素材沿组件到渲染服务的 HTTP 传输。

## 调用与取消

调用按 `(session_id, initiator_side, call_id)` 匹配。call ID 非零、按方向单调递增，在同一 Session 内不复用。父调用须为同一 Session 中仍在途的 Core 发起调用。deadline 为绝对 UTC 毫秒，子调用沿用或缩短父期限。取消为协作式，已完成的副作用保留。

载荷与 ErrorInfo 可同时存在以表示部分结果，调用方须保留两者。请求默认超时为 30 秒。Session 失败时，挂起调用取得真实错误；认证无效时关闭连接，避免暴露凭据。

## 调优与阶段预算

用 `alonabot tune list` 查看完整的当前调优表，包括名称、单位、默认值、生效值、约束与来源；`--args NAME=value` 使用同样的校验。[internal/tune/params.go](../../../internal/tune/params.go) 定义数值，[插件休眠](../reference/management/hibernation.md#插件休眠) 说明唤醒预算，[插件指南](https://alonabot.github.io/docs/tutorial/project) 说明延续、存储与任务。

帧上限固定为 4 MiB。阶段预算默认 HELLO 10s、配置 60s、迁移 15m、OnStart 60s、OnReady 30s；停止总预算 10s，其中排空 6s、OnStop 4s。

崩溃恢复窗口为五分钟，最多三次。组件自己的 Handler 与后台活动须响应取消。

## 菜单协议新增字段

### 菜单服务与配置

Core→Adapter 的 `adapter.command.menu` 执行 set/get/delete；插件→Core 的 `core.command.menu` 执行 set/get/delete/status/sync，省略实例时取在途父调用的可信实例。两者使用 schema_version=1。

`AdapterInstanceStartResponse.command_menu=5` 为可选消息，缺失时沿用 `adapter.commands.sync`；其 CommandMenuConfig 含 bool auto_sync_commands=1、clear_commands_on_disable=2。

`CommandSpec.menu=14` 缺省 false；可信 `MediaSource.mime=6` 为 string。

### 共用消息

- `CommandMenuRequest{instance_id=1, operation=2, menu=3}`
- `CommandMenu{scope=1, language_code=2, commands=3}`
- `CommandMenuScope{type=1, chat_id=2, user_id=3}`
- `CommandMenuEntry{name=1, description=2}`
- `CommandMenuResponse{commands=1, config=2, ready=3, last_error=4, positions=5}`
- `CommandMenuPosition{scope=1, language_code=2, mode=3, owner_plugin_id=4}`

commands/positions 均 repeated。scope 类型为 default/chat/chat_administrators/chat_member，插件只开放后三种。非空 `chat_id` 使用 `类型:会话ID`，话题不进入 scope。

### 事件载荷

`EventPayload.kind` 包含 command_menu_ready=13，string 字段为 adapter_id=1、adapter_instance_id=2、account_id=3、chat_id=4。Core 定向发送 `bot.command_menu_ready`，空 chat_id 表示实例手动就绪，非空为类型化聊天 ID，表示聊天可用。

Adapter 上报标准事件仍沿用原白名单。定义见 [Adapter 协议](../../../contracts/proto/alonabot/v1/adapter.proto)、[路由](../../../contracts/proto/alonabot/v1/route.proto)与[消息](../../../contracts/proto/alonabot/v1/message.proto)，生命周期与准入见[命令菜单](https://alonabot.github.io/docs/tutorial/commands#平台命令菜单)。

## 入站引用快照协议

入站 `ReferenceSegment.snapshot=3` 为可选 `ForwardItem`，其内联消息链保存原消息内容及平台提供的来源和时间。Core 在入站、节点查询及 PreEvent 回传边界检查快照归属，递归登记与签发其中的媒体；SDK 出站编码省略快照。使用方式见[入站引用 API](../reference/agent/inbound-references.md#读取入站引用)。

## 消息描述与只读预检协议

### 消息描述

`core.message.describe` 接收 `DescribeMessageRequest{to=1}`，返回 `MessageDescription{formats=1, extensions=2, combinations=3}`，使用 protobuf schema version 1。`to` 缺省时按可信父目标补齐，目标与发送共用当前准入规则。

SDK 的交互与定时用法见[出站消息 API](../reference/agent/outbound-messages.md#按目标查询与预检出站消息)。

### Adapter 声明

`AdapterDescriptor` 包含 message_formats=7、message_combinations=8；`ExtensionDeclaration` 包含 description=4、example_json=5。

`MessageFormat` 字段顺序为 name、version、status、description、schema_json、example_json、sources、text_limit、button_label_limit、adapter_id（编号 1～10）。

`MessageCombination` 为 name=1、formats=2、description=3、example_json=4。

SupportStatus 的 0/1/2 分别表示 unknown/supported/unsupported。消息定义见 [message.proto](../../../contracts/proto/alonabot/v1/message.proto)。

### 只读预检

`adapter.message.check` 复用 `AdapterSendRequest` 的实例、目标、消息链和代次，返回 CheckMessageResponse。SDK 注册表通过 `adapter.operations` 公布 `sdk/message.check`。Core 先核对目录、Session 与代次；在发送路径上，只有按钮或需租约的媒体触发此额外预检。

Store 只读补齐授权 MIME 并保留来源类别和 token，预检状态与错误可同时返回。

### 出站渲染

Core 在出站 Hook 前统一渲染通用 Markdown 并应用回复前缀；`TextSegment.core_markdown=4` 保留原格式归属，发送和预检按 Markdown 策略核对实际文本。每次 Hook 回包先补齐引用目标，再清除外部标记并从可追溯原文恢复归属；目录 Schema 隐藏该内部字段。`AdapterSendRequest` 只携带实例、目标、链和代次。

升级时配套构建 Core 与 Adapter SDK。

### 文本片段

`TextSegment` 保留旧 `format` 的字段号 2 与字段名。普通文本使用 `text`，富文本加上 `entities`，通用 Markdown 使用独立的 `Segment.markdown`。旧二进制 Protobuf 消息链仍可读取，字段 2 作为未知字段处理。

### 片段下标

`SendRequest.keep_segment_indexes=3` 由 `send.Options.KeepSegmentIndexes` 设置。true 时跟踪调用方原片段，逐 Hook 回传发现非等值改链即在平台副作用前返回 FAILED_PRECONDITION 和 REJECTED 回执。

### 会话目标

`Target.chat_id` 保存 `类型:会话ID`，话题仍由 `thread_id` 承载。会话操作的请求指定 `adapter_instance_id`，Core 从该实例补齐平台和账号。

### 回复配置

`SendRequest.reply_config=4` 缺省关闭。回复、流式发送、自动回复和命令用法提示显式设置该字段。Core 只在可信原消息的会话应用配置。显式修饰使用 `mention=5`、`quote=6`、`prefix=7` 和 `forward_threshold=8`；目标离开当前会话时，提及、引用和回复配置请求返回 INVALID_ARGUMENT。

## 工具注册与调用

### 工具路由

工具通过 `ROUTE_KIND_TOOL = 9` 注册。`RouteDescriptor.tool = 21` 携带名称、说明、缺省策略、副作用、访问范围及允许名单、重入开关和对象输入 Schema。`RouteDescriptor` 的公共字段 6～9 携带输入输出 Schema ID 和版本。

工具独占 `tool.<name>` 路由，普通 RPC 使用 `svc.<name>`，二者可以使用相同短名。工具的持久身份为 `plugin_id/name`。`ServiceSpec` 保留已删除字段的编号 5 和名称 `tool`。

### 提供方调用

Core 向提供方发送 `tool.<name>` 请求，Envelope 使用 Protobuf 编码、`alonabot.tool_invocation.v1` 和版本 1。[`ToolInvocation`](../../../contracts/proto/alonabot/v1/invocation.proto) 携带工具路由 ID、可信调用上下文、输入 Schema ID 和版本、原始 JSON 参数及直接调用方插件 ID。

提供方用声明的输出 Schema ID 和版本回复 JSON。有效结果可以与业务错误同帧返回。

### 工具确认

`ToolConfirmRequest.require_confirmation=4` 为 bool。`sdk/tool.RequireConfirmation` 设置该字段，使 allow 策略同样进入可信 Actor 的确认链；deny 仍优先。`tool.Authorize` 按操作策略决定是否进入确认链。

### 固定服务

工具固定服务使用下列 Protobuf 请求与响应，Schema 版本均为 1。字段编号与载荷定义见 [tool.proto](../../../contracts/proto/alonabot/v1/tool.proto)。

| 固定服务 | 请求 → 响应 | 父调用 |
| --- | --- | --- |
| `core.tool.list` | `ToolListRequest` → `ToolListResponse` | 可选 |
| `core.tool.invoke` | `ToolInvokeRequest` → `ToolInvokeResponse` | 必须活跃 |
| `core.tool.confirm` | `ToolConfirmRequest` → `ToolConfirmResponse` | 必须活跃 |
| `core.tool.sync_operations` | `ToolSyncOperationsRequest` → `ToolSyncOperationsResponse` | 可选，调用来自当前已绑定 Session |
| `core.tool.operation_policies` | `ToolOperationPoliciesRequest` → `ToolOperationPoliciesResponse` | 可选，后台使用 `default` |

同步只替换认证插件自己的声明，空列表撤回声明。操作名在列表内唯一，默认策略允许 ALLOW 或 CONFIRM，省略时为 ALLOW。查询按操作名排序，含 DENY，配置文件取自 Core 恢复的可信父附件。固定服务名在 [wire 服务表](../../../internal/wire/services.go) 定义。
