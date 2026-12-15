# 工具服务

本页说明工具路由的注册、提供方调用、确认字段与工具固定服务，面向实现工具调用链的维护者与 Agent 作者。
更新时机：工具路由字段、调用载荷或固定服务变化时。

SDK 侧的授权与托管操作见[工具授权与托管操作](../sdk/tool-authorization.md)。

## 工具路由

工具通过 `ROUTE_KIND_TOOL` 注册。`RouteDescriptor.tool` 携带名称、说明、缺省策略、副作用、访问范围及允许名单、重入开关和对象输入 Schema；输入输出 Schema ID 和版本沿用 `RouteDescriptor` 的公共字段，见 [route.proto](../../../contracts/proto/alonabot/v1/route.proto)。

工具独占 `tool.<name>` 路由，普通 RPC 使用 `svc.<name>`，二者可以使用相同短名。工具的持久身份为 `plugin_id/name`。`ServiceSpec` 已删除的 `tool` 字段保留为 reserved。

## 提供方调用

Core 向提供方发送 `tool.<name>` 请求，Envelope 使用 Protobuf 编码、`alonabot.tool_invocation.v1` 和版本 1。[`ToolInvocation`](../../../contracts/proto/alonabot/v1/invocation.proto) 携带工具路由 ID、可信调用上下文、输入 Schema ID 和版本、原始 JSON 参数及直接调用方插件 ID。

提供方用声明的输出 Schema ID 和版本回复 JSON。有效结果可以与业务错误同帧返回。

## 工具确认

`sdk/tool.RequireConfirmation` 设置 `ToolConfirmRequest.require_confirmation`，使 allow 策略同样进入可信 Actor 的确认链；deny 仍优先。`tool.Authorize` 按操作策略决定是否进入确认链。

## 固定服务

工具固定服务使用下列 Protobuf 请求与响应，Schema 版本均为 1。字段编号与载荷定义见 [tool.proto](../../../contracts/proto/alonabot/v1/tool.proto)。

| 固定服务 | 请求 → 响应 | 父调用 |
| --- | --- | --- |
| `core.tool.list` | `ToolListRequest` → `ToolListResponse` | 可选 |
| `core.tool.invoke` | `ToolInvokeRequest` → `ToolInvokeResponse` | 必须活跃 |
| `core.tool.confirm` | `ToolConfirmRequest` → `ToolConfirmResponse` | 必须活跃 |
| `core.tool.sync_operations` | `ToolSyncOperationsRequest` → `ToolSyncOperationsResponse` | 可选，调用来自当前已绑定 Session |
| `core.tool.operation_policies` | `ToolOperationPoliciesRequest` → `ToolOperationPoliciesResponse` | 可选，后台使用 `default` |

同步只替换认证插件自己的声明，空列表撤回声明。操作名在列表内唯一，默认策略允许 ALLOW 或 CONFIRM，省略时为 ALLOW。查询按操作名排序，含 DENY，配置文件取自 Core 恢复的可信父附件。固定服务名在 [wire 服务表](../../../internal/wire/services.go) 定义。
