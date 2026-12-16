# AI 钩子、提示词与响应修改

本页说明 Agent 钩子的登记、阶段接口、载荷、注入与流式修改契约，面向编写 Agent 钩子与观察者的组件作者。
更新时机：钩子阶段、载荷字段、注入规则或执行顺序变化时。

插件和子插件用 `AgentHook` 登记修改阶段，用 `AgentObserver` 登记观察阶段。阶段由 `sdk/agent/hook` 声明。

```go
p.AgentHook(hook.BeforeRequest, "weather").
    Priority(10).
    Handle(func(c *sdk.AgentHookContext, in hook.RequestInput) (hook.RequestPatch, error) {
        return hook.RequestPatch{Injections: []hook.InjectionChange{{
            Op: hook.Upsert, Key: "forecast", Scope: hook.Request,
            Text: "Give temperatures in degrees Celsius.",
        }}}, nil
    })
```

每项登记要求插件内稳定 ID，提供 `Priority(int32)` 和类型化 `Handle`。内部登记为普通 Service，附带通用重入声明和当前 `@agent` 调用授权。

Agent 按 `(priority, plugin_id, route_id)` 顺序执行，优先级数值越小越先。

修改与观察钩子都可用 `.Optional()` 标记为可选。缺省为 required，发现服务时通过 `Descriptor.Optional` 读取。

## 阶段接口

| 注册入口 | 输入 | 返回值与作用 |
|---|---|---|
| `BeforeRun` | `RunInput` | `RunPatch`：调整初始请求及注入；对话轮次可返回 `hook.RunPatch{Skip: true}`，在模型执行前以 `TurnSilent` 结束。`RunInput.Metadata` 提供[主动对话](turn.md)的插件标注。 |
| `BeforeRequest` | `RequestInput` | `RequestPatch`：调整当前版本模型请求及注入 |
| `BeforeCompact` | `CompactInput` | `CompactPatch`：追加一段摘要保留重点 |
| `AfterCompact` | `CompactOutcome` | `error`：观察已发布的检查点 |
| `RewriteResponse` | `ResponseInput` | `ResponsePatch`：修改完整模式的响应文本 |
| `RewriteStream` | `StreamInput` | `StreamPatch`：修改、暂存及 flush 流式文本 |
| `BeforeToolCall` | `ToolCallInput` | `ToolCallPatch`：修改当前工具调用的参数 |
| `AfterToolCall` | `ToolResultInput` | `ToolResultPatch`：修改提供给模型的工具结果文本 |
| `OnResponse` | `ResponseOutcome` | `error`：观察最终响应、用量及错误 |
| `AfterRun` | `RunOutcome` | `error`：观察 Run 结果及错误。`BeforeRun` 返回的 `RunPatch.Skip` 生效时，本轮消息不写入历史，`RunOutcome.Skipped` 为 `true`，`HistoryWritten` 为 `false`。 |

### 调用上下文

公共 `Meta` 包含：

- `RunID string`：独立 `llm.Generate` 和手动 `/compact` 时为空；手动压缩仍有 `Session`。
- `RequestID string`：进入模型请求阶段后设置。
- `Iteration int`：Run 中从 `1` 开始的模型请求轮次。
- `GoalID string`：由 Goal 发起时设置。

- `Session string`（`session,omitempty`）：会话 SID，仅对话轮次与定时任务有值。
- `HistoryKey string`（`history_key,omitempty`）：Agent 历史键，仅对话轮次有值。
- `Persona string`（`persona,omitempty`）：本轮人格名，内置缺省提示时为空。

钩子输入统一携带 Meta。可信调用身份、权限、取消和截止通过 `*sdk.AgentHookContext` 提供。

### Run 输入与回合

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

`RequestView.Persona string`（`persona`）保存当前人格的原始提示词。`RequestPatch.Persona *string`（`persona,omitempty`）非 nil 时只替换本次请求的人格，指向空字符串时清空。BeforeRun 的 `RunInput.Request.Input.System` 仍为当前人格提示。

### 查询注入

`RequestInput.Injections` 同时包含 Agent 自身段落与插件注入。每段的 PluginID 标明所有者，Agent 自身段落使用 Agent 的插件 ID，Key 与内容由各 Agent 的文档定义。切片顺序即发给模型的顺序。SDK 不预设特定 Agent 的段落字段或常量。

`RequestInput.Injection(pluginID, key string) (Injection, bool)` 返回 PluginID 与 Key 均匹配的第一段。`RequestInput.SystemText() string` 以空行拼接 Persona 与各注入的 Text（按切片顺序），跳过空串。

Injection 包含可信 PluginID/RouteID、Key、Scope、Text。

插件只能 Upsert 或 Delete 自己的注入，Agent 与其他插件的段落只读；不提供改写整段系统提示词的字段。

### 补丁与错误处理

Patch 使用指针区分“保持原值”和“设为空值”。响应改写仅修改文本；模型身份、实际 token 用量和执行结果保持真实记录。工具参数修改后按最终参数进行 Schema 校验及既有工具策略检查。

RequestPatch 的 Persona、Messages、Model、MaxOutputTokens、Tools 为指针；RunPatch.Request 也为指针；nil 保持值，指向空值允许显式清空。Replay 保持原样。输出 token 规则沿用 llm.Request。

ToolCallPatch.Arguments 的 nil 保持参数，非 nil 必须为有效 JSON 对象；ToolResultPatch.Text 和 ResponsePatch.Text 的 nil 保持文本，指向空串显式清空。

### 响应、工具与观察者载荷

ResponseInput/ResponseOutcome.Response 为实际模型响应，后者另含 Failure。ToolCallInput.Call、ToolResultInput.Result 保留实际调用和结果。观察者的公共服务输出为 `Observed {}`，SDK Handle 仍只返回 error。

### 错误处理

修改阶段默认 required，错误终止当前操作；`.Optional()` 允许跳过调用级错误。观察阶段错误完整记录，继续后续观察者。

## 媒体视图与上下文压缩

`BeforeRun` 的 `Inputs[].Media` 和 `BeforeRequest` 的 `Request.Messages[].Media` 只含 `MediaMetadata`（模态、MIME、字节数、文件名）。

`RunInput.Request.Input.Messages` 沿用 `llm.Message`，钩子可调用 `Modality()` 读取模态。Agent 构造钩子载荷时须从消息副本中移除 token，自己保管实际引用，应用补丁时保留原有授权。SDK 按字段原样序列化。

### 压缩钩子的调用顺序

SDK 提供注册和 JSON 契约，配套 Agent 按 `hook_allowed_plugins` 准入并同步派发：

1. 每次选定移出记录后调用 `BeforeCompact`。`Records` 按原顺序提供 `Speaker`、`Role`、`Text`，媒体转成文字占位，工具调用转成紧凑摘要。同轮临时工具摘要不触发压缩钩子。
2. `Trigger` 为 `CompactAuto`（`auto`）或 `CompactManual`（`manual`）。
   - `Mode` 为 `CompactSummary`（`summary`）时，`compression_prompt` 后先放用户 `Focus`，再按钩子顺序放标有插件 ID 的 `Contributions`。后续插件可读前文，只能通过 `AppendFocus` 追加自己的一段。内部摘要请求跳过 `BeforeRequest` 和 `OnResponse`。
   - `CompactTrim`（`trim`）仍调用两阶段，忽略追加内容，`Summary` 为空。
3. 检查点发布后、下一次模型请求发出前调用 `AfterCompact`，提供同一批记录和新摘要。已有更大范围检查点或 `/new` 重置导致发布作废时跳过。回退到较小模型窗口时，同一请求可再次压缩，两批记录互不重叠；`BeforeRequest` 仍只调用一次。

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
- Request 注入作用于对应的一次模型请求；`BeforeRun` 返回的 Request 注入作用于第一次请求。
- Run 注入持续到当前版本 Run 结束；独立 `llm.Generate` 接受 Request 注入。
- 插件注入按钩子顺序排列，同一路由内按 key 排序。
- Agent 将自身段落与插件注入统一拼装为有效 Injections 切片，置于 Persona 之后。
- 钩子分别读取基础请求和有效注入列表，后续请求重新拼装。
- 注入内容保持运行态；长期历史由业务明确写入。

### 按插件和作用域注入的示例

插件 A 在 BeforeRun 中返回 `{Op: Upsert, Key: "location", Scope: Run, Text: "location: Singapore"}`；插件 B 返回 `{Op: Upsert, Key: "temperature", Scope: Run, Text: "temperature: 28 C"}`。

两个插件各自保留所有权，Agent 将两段内容按钩子顺序纳入有效 Injections 列表。A 再次 Upsert 同键会更新位置；B 返回 `{Op: Delete, Key: "temperature", Scope: Run}` 明确删除温度。

A 在 BeforeRequest 中为 location 返回 Request 注入只覆盖本请求，请求结束恢复 A 的 Run 位置。BeforeRun 返回的 Request 注入只用于第一次请求。

因此，A 的位置与 B 的温度可同时保留至 Run 结束，各自更新也互不覆盖。

## 流式修改

`StreamInput`：

| 字段 | 规格 |
|---|---|
| `Meta` | 当前 Run／模型请求信息 |
| `Phase` | `Start`、`Delta`、`End`、`Abort` |
| `Text string` | `Delta` 时的输入文本 |
| `State json.RawMessage` | 当前钩子上一次返回的私有流状态 |
| `Failure` | `Abort` 时的错误信息 |

`StreamPatch`：

| 字段 | 规格 |
|---|---|
| `Texts []string` | 输出零段、一段或多段文本 |
| `State json.RawMessage` | 后续事件继续使用的状态，返回 nil 清空 |

Agent 按“钩子服务＋RequestID”隔离状态。

- `Start` 初始化状态。
- `Delta` 可暂存文本，例如等待被拆开的关键词。
- `End` 输出剩余缓冲；上游 flush 的文本先经过下游 Delta 处理，再执行下游 End。
- `Abort` 用于清理；已断链时由 Agent 回收本地状态。
- 流式修改发生在交付前，已交付文本保持确定。
- `RewriteResponse` 用于完整模式；流式结束后通过 `OnResponse` 观察改写后的汇总结果。
- 后续模型上下文、Run 结果和聊天历史使用改写后的内容。

### 跨块改写示例

跨 chunk 改写可将 `"sec"` 暂存在 StreamPatch.State，在下一块 `"ret"` 到来时输出 `"[redacted]"`。每次 Delta 合并私有缓冲和当前文本，输出已可确定的前缀，把剩余内容编码回 State。

End 必须输出余下缓冲并将 State 设为 nil。上游 End 输出先经过下游 Delta，再对下游执行 End；Abort 清理状态且无需补发文本。每个钩子服务与 RequestID 分别保存 State。
