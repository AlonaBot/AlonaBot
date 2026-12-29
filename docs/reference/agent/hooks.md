# AI 钩子、提示词与响应观察

本页说明 Agent 钩子的登记、阶段接口、载荷、注入与响应观察契约，面向编写 Agent 钩子与观察者的组件作者。
更新时机：钩子阶段、载荷字段、注入规则或执行顺序变化时。

插件和子插件通过按阶段拆分的独立方法登记 Agent 钩子与观察者（例如 `p.BeforeAgentRequest()`、`p.AfterAgentRun()`、`p.BeforeAgentCompact()`），载荷与补丁类型由 `sdk/agent/hook` 和 `sdk/agent/hook/compact` 定义。

```go
p.BeforeAgentRequest().
    Priority(10).
    Handle(func(c *sdk.AgentHookContext, in hook.RequestInput) (hook.RequestPatch, error) {
        return hook.RequestPatch{Injections: []hook.InjectionChange{{
            Op: hook.Upsert, Key: "forecast", Scope: hook.Request,
            Text: "Give temperatures in degrees Celsius.",
        }}}, nil
    })
```

每项登记默认使用阶段名本身作为服务名（如 `agent.hook.beforerequest`），同一插件或子插件在同一阶段登记多个钩子时通过 `.ID("...")` 追加阶段内后缀（拼为 `agent.hook.<stage>.<id>`，仅允许 `[a-z0-9_.]` 且总长不超过 64 字节）。各入口提供 `.Priority(int32)`、`.Optional()` 和类型化 `.Handle(...)`，内部登记为普通 Service，附带通用重入声明和当前 `@agent` 调用授权。

Agent 按 `(priority, plugin_id, route_id)` 顺序执行，优先级数值越小越先。

修改与观察钩子都可用 `.Optional()` 标记为可选。缺省为 required，发现服务时通过 `Descriptor.Optional` 读取。

## 阶段接口

| 注册入口 | 输入 | 返回值与作用 |
|---|---|---|
| `BeforeAgentRun()` | `hook.RunInput` | `hook.RunPatch`：调整初始请求及注入；对话轮次可返回 `hook.RunPatch{Skip: true}`，在模型执行前以 `turn.Silent` 结束。`RunInput.Metadata` 提供[主动对话](turn.md)的插件标注。 |
| `BeforeAgentRequest()` | `hook.RequestInput` | `hook.RequestPatch`：调整当前版本模型请求及注入 |
| `RewriteAgentResponse()` | `hook.ResponseInput` | `hook.ResponsePatch`：改写一次性 `llm.Generate` 响应正文 |
| `RewriteAgentStream()` | `hook.StreamInput` | `hook.StreamPatch`：逐段改写流式正文 |
| `BeforeAgentToolCall()` | `hook.ToolCallInput` | `hook.ToolCallPatch`：替换参数或拦截调用 |
| `AfterAgentToolCall()` | `hook.ToolResultInput` | `hook.ToolResultPatch`：改写模型和历史摘要使用的结果文字 |
| `BeforeAgentCompact()` | `compact.Input` | `compact.Patch`：追加一段摘要保留重点 |
| `AfterAgentCompact()` | `compact.Outcome` | `error`：观察已发布的检查点 |
| `OnAgentResponse()` | `hook.ResponseOutcome` | `error`：观察最终响应、用量及错误 |
| `AfterAgentRun()` | `hook.RunOutcome` | `error`：观察 Run 结果及错误。`BeforeAgentRun` 返回的 `RunPatch.Skip` 生效时，本轮消息不写入历史，`RunOutcome.Skipped` 为 `true`，`HistoryWritten` 为 `false`。 |

### 响应改写

官方 Agent 在 `OnAgentResponse` 前应用 `RewriteAgentResponse`，只替换 `Text`，保留模型名和用量。对话、插件轮次、定时任务、`agent.Run` 和流式生成使用 `RewriteAgentStream`，仅传正文，跳过思考和工具调用。摘要、图片转述等内部请求跳过这四个修改钩子。

有正文的模型请求依次经过 `Start`、若干 `Delta` 和 `End`，没有正文时不触发。Agent 合并增量后再调用：不能编辑消息的会话和定时任务在正文收齐后只触发一次 `Delta`；其他入口立即处理第一段，之后最多每秒一次，请求工具或正文结束时立即处理剩余文字。Agent 按钩子和 `RequestID` 分别保存 `State`。上一个钩子的输出（含 `End` 吐出的文字）合并为下一个钩子的一次 `Delta`（为空时跳过），再执行其 `End`，在执行工具前交付。失败、取消或追补打断时丢弃未处理的文字并改用 `Abort`，忽略其输出。整段正文被清空时静默结束，不报空回复错误。

### 工具调用前后

`BeforeAgentToolCall` 覆盖插件工具、MCP、内置工具和平台动作，延迟转发以实际目标为准。各钩子依次读取前序修改后的参数，随后 Agent 才校验参数、检查策略、请求用户确认并执行。`Arguments` 与 `Block` 同时设置，或单独设置 `Terminate` 而未设置 `Block`，均返回 `InvalidArgument`。

首个 `Block` 停止后续钩子，被拦截的调用计入次数，模型可见错误和 `Reason`。同时设置 `Terminate` 会立即跳过同批剩余调用并结束本轮，有待处理的追补输入时仍继续。工具自身在成功后请求结束的规则见[固定服务](../protocol/builtin-services.md)。

`AfterAgentToolCall` 在执行成功或失败后、结果送入模型前运行，被拦截或跳过的调用不触发该钩子。`Text` 只影响模型看到的文字和历史摘要。`Raw`、`Failure`、回执、图片与结束标记保持原值，执行追踪保留原始结果。

### 调用上下文

公共 `Meta` 包含：

- `RunID string`：独立 `llm.Generate` 和手动 `/compact` 时为空；手动压缩仍有 `Session`。
- `RequestID string`：进入模型请求阶段后设置。
- `Iteration int`：Run 中从 `1` 开始的模型请求序号。
- `Session string`（`session,omitempty`）：会话 SID，仅对话轮次与定时任务有值。
- `HistoryKey string`（`history_key,omitempty`）：Agent 历史键，仅对话轮次有值。
- `Persona string`（`persona,omitempty`）：本轮人格名，内置缺省提示时为空。

钩子输入统一携带 Meta。可信调用身份、权限、取消和截止通过 `*sdk.AgentHookContext` 提供。

### Run 输入

RunInput 的 Request 为初始 RunRequest，Injections 为当前有效列表。

TurnInput 包含 Text string（text，与历史保存一致的用户输入）、Speaker string（speaker,omitempty，发言人用户字符串）、Message string（message,omitempty，触发消息句柄，按钮等无消息时为空）。

RunInput 与 RunOutcome 均包含 Inputs []TurnInput（inputs,omitempty），按到达顺序排列，没有用户输入的 Run 为空。

### Run 结果与投递

RunOutcome.Result 为已确认 RunResult，另含 Failure。RunOutcome 另含 Deliveries []Delivery（deliveries,omitempty）与 HistoryWritten bool（history_written，始终编码），记录逐段投递与本轮历史写入结果。

Delivery 包含 Text string（text，实际投递文本）、Messages []string（messages,omitempty，按发送顺序的平台已接受消息句柄）、Failure *agent.Failure（failure,omitempty，未完整投递原因）。

### 模型请求视图

模型请求视图包含人格原文、完整消息序列、模型、输出 token 配置及本次模型实际可见的工具。消息能够表达 assistant 工具调用和对应工具结果。Provider 私有状态保持只读。

RequestInput 的 Request 为 RequestView，Injections 为当前有效列表。RequestView 包含 Persona、Messages、Model、MaxOutputTokens、Tools。

Message 的 Role 使用 hook.Role，常量为 RoleUser/RoleAssistant/RoleTool，ToolCalls 保存 assistant 调用，ToolResult 保存对应结果，Replay 为 Provider 私有只读 JSON。Tool 的 Name 为完整标识，Description 为工具说明，InputSchema 为 JSON Schema。

`RequestView.Persona string`（`persona`）保存当前人格的原始提示词。`RequestPatch.Persona *string`（`persona,omitempty`）非 nil 时只替换本次请求的人格，指向空字符串时清空。BeforeAgentRun 的 `RunInput.Request.Input.System` 仍为当前人格提示。

### 查询注入

`RequestInput.Injections` 同时包含 Agent 自身段落与插件注入。每段的 PluginID 标明所有者，Agent 自身段落使用 Agent 的插件 ID，Key 与内容由各 Agent 的文档定义。切片顺序即发给模型的顺序。SDK 不预设特定 Agent 的段落字段或常量。

`RequestInput.Injection(pluginID, key string) (Injection, bool)` 返回 PluginID 与 Key 均匹配的第一段。`RequestInput.SystemText() string` 以空行拼接 Persona 与各注入的 Text（按切片顺序），跳过空串。

Injection 包含可信 PluginID/RouteID、Key、Scope、Text。

插件只能 Upsert 或 Delete 自己的注入，Agent 与其他插件的段落只读；不提供改写整段系统提示词的字段。

### 补丁与错误处理

`RunPatch.Request` 是 `*hook.RunRequestPatch`。`Messages`、`System`、`Model`、`MaxOutputTokens`、`Fallback`、`Tools` 分别应用，缺省字段保留当前值。例如 `hook.RunRequestPatch{Fallback: new(false)}` 只关闭模型回退。`Tools` 指向空的 `agent.ToolSelection` 时关闭工具。

`RequestPatch` 的 `Persona`、`Messages`、`Model`、`MaxOutputTokens`、`Tools` 也用指针区分保留原值和显式清空。`Replay` 保持原样，输出 token 规则沿用 `llm.Request`。

`ResponseOutcome.Response` 保存实际模型响应，`Failure` 记录失败原因。观察者的公共服务输出为 `hook.Observed{}`，SDK 的 `Handle` 回调只返回 `error`。

### 错误处理

修改阶段默认 required，错误终止当前操作；`.Optional()` 允许跳过调用级错误。观察阶段错误完整记录，继续后续观察者。

## 媒体视图与上下文压缩

`BeforeAgentRun` 的 `Inputs[].Media` 和 `BeforeAgentRequest` 的 `Request.Messages[].Media` 只含 `MediaMetadata`（模态、MIME、字节数、文件名）。

`RunInput.Request.Input.Messages` 沿用 `llm.Message`，钩子可调用 `Modality()` 读取模态。Agent 构造钩子载荷时须从消息副本中移除 token，自己保管实际引用，应用补丁时保留原有授权。SDK 按字段原样序列化。

### 压缩钩子的调用顺序

SDK 提供注册和 JSON 契约，配套 Agent 按 `hook_allowed_plugins` 准入并同步派发：

1. 每次选定移出记录后调用 `BeforeAgentCompact`。`Records` 按原顺序提供 `Speaker`、`Role`、`Text`，媒体转成文字占位，工具调用转成紧凑摘要。同轮临时工具摘要不触发压缩钩子。
2. `Trigger` 为 `compact.Auto`（`auto`）或 `compact.Manual`（`manual`）。
   - `Mode` 为 `compact.Summary`（`summary`）时，`compression_prompt` 后先放用户 `Focus`，再按钩子顺序放标有插件 ID 的 `Contributions`。后续插件可读前文，只能通过 `AppendFocus` 追加自己的一段。内部摘要请求跳过 `BeforeAgentRequest` 和 `OnAgentResponse`。
   - `compact.Trim`（`trim`）仍调用两阶段，忽略追加内容，`Summary` 为空。
3. 检查点发布后、下一次模型请求发出前调用 `AfterAgentCompact`，提供同一批记录和新摘要。已有更大范围检查点或 `/new` 重置导致发布作废时跳过。回退到较小模型窗口时，同一请求可再次压缩，两批记录互不重叠；`BeforeAgentRequest` 仍只调用一次。

## 提示词注入

```text
InjectionChange:
    Op    Upsert | Delete
    Key   string
    Scope Request | Run
    Text  string
```

`RunPatch`、`RequestPatch` 均可返回 `[]InjectionChange`。

规则固定为：

- 所有者由 Agent 根据钩子服务身份确定。
- 存储键为 `(plugin_id, scope, key)`。
- 同一键 `Upsert` 更新文本；`Delete` 显式删除。
- 同名 Request 注入在当前请求中覆盖本插件的 Run 注入；请求结束后恢复 Run 注入。
- Request 注入作用于对应的一次模型请求；`BeforeAgentRun` 返回的 Request 注入作用于第一次请求。
- Run 注入持续到当前版本 Run 结束；独立 `llm.Generate` 接受 Request 注入。
- 插件注入按钩子顺序排列，同一路由内按 key 排序。
- Agent 将自身段落与插件注入统一拼装为有效 Injections 切片，置于 Persona 之后。
- 钩子分别读取基础请求和有效注入列表，后续请求重新拼装。
- 注入内容保持运行态；长期历史由业务明确写入。

### 按插件和作用域注入的示例

插件 A 在 BeforeAgentRun 中返回 `{Op: Upsert, Key: "location", Scope: Run, Text: "location: Singapore"}`；插件 B 返回 `{Op: Upsert, Key: "temperature", Scope: Run, Text: "temperature: 28 C"}`。

两个插件各自保留所有权，Agent 将两段内容按钩子顺序纳入有效 Injections 列表。A 再次 Upsert 同键会更新位置；B 返回 `{Op: Delete, Key: "temperature", Scope: Run}` 明确删除温度。

A 在 BeforeAgentRequest 中为 location 返回 Request 注入只覆盖本请求，请求结束恢复 A 的 Run 位置。BeforeAgentRun 返回的 Request 注入只用于第一次请求。

因此，A 的位置与 B 的温度可同时保留至 Run 结束，各自更新也互不覆盖。
