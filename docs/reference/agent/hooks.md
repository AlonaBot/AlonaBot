# AI 钩子、提示词与响应观察

本页说明 Agent 如何发现和调用钩子，以及各阶段的执行顺序、提示词注入、正文改写、工具拦截与上下文压缩规则，面向实现 Agent 组件与维护 SDK 的贡献者。
更新时机：钩子阶段、执行顺序、注入规则、改写规则或错误处理变化时。

插件如何编写钩子见文档站的 [AI Hook](https://alonabot.github.io/docs/advanced/agent-hooks)，字段见 [`sdk/agent/hook`](https://pkg.go.dev/github.com/AlonaBot/AlonaBot/sdk/agent/hook) 与 [`hook/compact`](https://pkg.go.dev/github.com/AlonaBot/AlonaBot/sdk/agent/hook/compact) 的 go doc。

涉及有序内容的轮次、请求、响应钩子使用 Schema 版本 2。`Content` 保留顺序，媒体仅展示元数据。改写应保留角色与媒体位置。`Replay` 按调用 ID 关联。

## 登记与顺序

每个钩子登记为插件的一项普通服务，允许 `@agent` 调用，并声明可重入。

- **服务名**：`agent.hook.<阶段小写>`，例如 `agent.hook.beforerequest`。同一插件在同一阶段登记多个钩子时追加 `.<id>`，完整服务名不超过 64 字节。
- **执行顺序**：`(priority, plugin_id, route_id)`，优先级数值小的先执行。
- **可选钩子**：用 `.Optional()` 标记，Agent 从 `Descriptor.Optional` 读取，缺省为必需。

官方 Agent 执行摘要、图片转述等内部请求时，不调用修改阶段的钩子。压缩摘要的请求也不触发 `OnAgentResponse`。

## 阶段接口

| 登记入口 | 类型 | 作用 |
| --- | --- | --- |
| `BeforeAgentRun` | 修改 | 调整初始请求与注入，或跳过本轮 |
| `BeforeAgentRequest` | 修改 | 调整一次模型请求与注入 |
| `RewriteAgentResponse` | 修改 | 改写 `llm.Generate` 的一次性正文 |
| `RewriteAgentStream` | 修改 | 逐段改写流式正文 |
| `BeforeAgentToolCall` | 修改 | 替换工具参数，或拦截调用 |
| `AfterAgentToolCall` | 修改 | 改写模型看到的工具结果 |
| `BeforeAgentCompact` | 修改 | 为压缩摘要追加一段重点 |
| `AfterAgentCompact` | 观察 | 接收已发布的检查点 |
| `OnAgentResponse` | 观察 | 接收改写后的响应、用量与错误 |
| `AfterAgentRun` | 观察 | 接收 Run 的结果、投递记录与错误 |

`BeforeAgentRun` 返回 `Skip` 时，对话轮次在调用模型前以 `silent` 结束。本轮消息不写入历史，`AfterAgentRun` 收到的 `Skipped` 为 `true`。

### 补丁与错误处理

补丁中的指针字段为 `nil` 时保留原值，指向零值时清空。例如空的 `ToolSelection` 关闭工具，指向空字符串的 `RequestPatch.Persona` 清空本次请求的人格。

| 阶段 | 钩子出错时 |
| --- | --- |
| 修改，必需 | 终止当前操作 |
| 修改，可选 | 跳过这个钩子 |
| 观察 | 记录错误，继续通知后面的观察者 |

### 调用上下文

可信的调用身份、权限、取消和期限由 `*sdk.AgentHookContext` 提供，载荷中的 `Meta` 只用于关联。以下情况中 `Meta` 的字段为空：

| 字段 | 为空的情况 |
| --- | --- |
| `RunID` | 独立的 `llm.Generate` 和手动 `/compact` |
| `RequestID` | 尚未进入模型请求 |
| `Session` | 不是对话轮次或定时任务 |
| `HistoryKey` | 不是对话轮次 |

### 媒体视图

钩子只能看到媒体的模态、MIME、大小和文件名。Agent 构造载荷时必须从消息副本中移除令牌，自己保管实际引用，应用补丁时保留原有授权。SDK 不做过滤，按收到的字段序列化。

`Replay` 是供应商的私有状态，钩子只能读取。

## 提示词注入

`RunPatch` 与 `RequestPatch` 用 `Upsert` 和 `Delete` 修改注入。注入只存在于运行期间，不写入历史。

- **所有者**：Agent 根据钩子的服务身份确定。插件只能修改自己的注入，其他插件和 Agent 自身的段落只读。
- **键**：`(plugin_id, scope, key)`。同一键再次 `Upsert` 时更新文本。
- **顺序**：按钩子顺序排列，同一路由内按 key 排序。

| 作用域 | 有效期 |
| --- | --- |
| `Request` | 一次模型请求。由 `BeforeAgentRun` 返回时，用于第一次请求 |
| `Run` | 到 Run 结束 |

同名的 `Request` 注入在当前请求中覆盖本插件的 `Run` 注入，请求结束后恢复。独立的 `llm.Generate` 只接受 `Request` 注入。

### 注入位置

`Position` 决定注入放在哪里，与作用域无关，也不是键的一部分。

| 位置 | 含义 |
| --- | --- |
| `system`（缺省） | 系统提示词，在人格之后 |
| `turn` | 当前输入之后、工具往返之前 |
| `request_end` | 最近的工具结果之后 |

Agent 支持后两种位置时，须在 `Meta` 中设置 `InjectionPositions`。没有设置时，SDK 拒绝使用这两种位置的 `Upsert`，返回 `FailedPrecondition`，避免旧版 Agent 把参考资料当作系统指令。

## 正文改写

`RewriteAgentResponse` 只处理 `llm.Generate` 的一次性响应，只替换正文，保留模型名和用量。对话、主动轮次、定时任务、`agent.Run` 和流式生成都使用 `RewriteAgentStream`，只传正文，不传思考和工具调用。

有正文的模型请求依次触发一次 `Start`、若干次 `Delta` 和一次 `End`。Agent 遵守以下规则：

- **合并增量**：不能编辑消息的会话和定时任务在正文收齐后只触发一次 `Delta`。其他入口立即处理第一段，之后最多每秒一次。请求工具或正文结束时，立即处理剩余文字。
- **状态**：按钩子和 `RequestID` 分别保存 `State`。
- **多个钩子**：前一个钩子的输出（含 `End` 的输出）合并为后一个钩子的一次 `Delta`，为空时跳过，然后执行后一个钩子的 `End`。全部完成后再执行工具。
- **中断**：失败、取消或被追加输入打断时，丢弃未处理的文字，用 `Abort` 代替 `End` 并忽略其输出。
- **正文全部清空**时静默结束，不报告空回复错误。

## 工具调用前后

`BeforeAgentToolCall` 覆盖插件工具、MCP、内置工具和平台动作。延迟转发的调用以实际目标为准。

1. 钩子依次执行，后面的钩子读取前面修改过的参数。
2. 第一个 `Block` 停止后续钩子。被拦截的调用计入次数，模型会看到错误和 `Reason`。
3. 没有拦截时，Agent 才校验参数、检查策略、请求用户确认并执行。

`Block` 同时设置 `Terminate` 时，跳过同一批的剩余调用并结束本轮。有待处理的追加输入时仍继续。`Arguments` 与 `Block` 同时设置，或只设置 `Terminate`，都返回 `InvalidArgument`。工具自己请求结束的规则见[工具固定服务](../protocol/builtin-services.md#工具固定服务)。

`AfterAgentToolCall` 在执行成功或失败后、结果送入模型前运行。它只改变模型看到的文字和历史摘要，原始结果、错误、回执、图片与结束标记不变。被拦截或跳过的调用不触发。

## 压缩钩子的调用顺序

Agent 按 `hook_allowed_plugins` 准入，同步调用压缩钩子。自动压缩与手动 `/compact` 使用同样的顺序：

1. 选定要移出的记录后，调用 `BeforeAgentCompact`。记录按原顺序提供，媒体转成文字占位，工具调用转成摘要。后面的插件能读到前面插件追加的内容，但只能追加自己的一段。
2. 生成摘要。提示词依次为 `compression_prompt`、用户指定的重点，以及按钩子顺序排列并标有插件 ID 的追加内容。
3. 检查点发布后、下一次模型请求前，调用 `AfterAgentCompact`，提供同一批记录和新摘要。

- **裁剪模式**（`trim`）不生成摘要，忽略追加内容，但仍调用两个钩子。
- **不触发**：只在同一轮内压缩临时工具摘要时，不调用压缩钩子。
- **发布作废**：已有范围更大的检查点，或 `/new` 重置了会话时，跳过 `AfterAgentCompact`。
- **重复压缩**：回退到窗口更小的模型时，同一请求可以再次压缩，两批记录不重叠。`BeforeAgentRequest` 仍只调用一次。
