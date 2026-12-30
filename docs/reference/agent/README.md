# Agent API

本目录说明 Core、SDK 与 Agent 组件之间的服务契约，包括模型服务、Run、主动对话、钩子和会话上下文，面向实现 Agent 组件与维护 SDK 的贡献者。
更新时机：新增、改名或删除本目录的页面，或模型服务、会话上下文、服务目标或错误规则变化时。

插件如何调用这些能力，见文档站的[调用大模型](https://alonabot.github.io/docs/advanced/llm)、[Agent SDK](https://alonabot.github.io/docs/advanced/agent-sdk)与 [AI Hook](https://alonabot.github.io/docs/advanced/agent-hooks)。请求与响应的字段见 [`sdk/ai`](https://pkg.go.dev/github.com/AlonaBot/AlonaBot/sdk/ai) 和 [`sdk/agent`](https://pkg.go.dev/github.com/AlonaBot/AlonaBot/sdk/agent) 的 go doc。

| 页面 | 内容 |
| --- | --- |
| [`generate-run.md`](generate-run.md) | 模型生成与 Agent Run 的媒体授权、流式和部分结果规则 |
| [`turn.md`](turn.md) | 主动对话的服务、状态与交付规则 |
| [`hooks.md`](hooks.md) | 钩子的调用顺序、提示词注入、正文改写、工具拦截与压缩 |

## 可用状态

| 组成 | 负责的部分 |
| --- | --- |
| SDK | 公共类型、调用入口与钩子登记 |
| Core | 服务发现、`@agent` 角色解析、调用授权、回调重入与流式传输 |
| Agent 组件 | 注册下列服务，执行工具循环、钩子调度、轮次管理和自动交付 |

服务不可用时，调用方收到以下错误：

| 错误 | 原因 |
| --- | --- |
| `NotFound` | 当前 Agent 没有注册该服务 |
| `Unavailable` | 没有可用的 Agent |
| `Unsupported` | 会话没有协商到所需的[协议能力](../protocol/services.md#能力协商与调用错误) |

## 模型服务

Agent 实现模型服务时遵守以下规则：

- **输入校验**由 Agent 负责。`ai.generate.v2` 与 `ai.embed` 的 `Model` 为空时使用 Agent 的缺省模型，其余服务必须指定。
- **实际模型**：响应的 `Model` 填实际使用的模型配置名。
- **用量**：供应商没有报告时省略字段，报告为零时保留零。
- **部分结果**：响应可以与错误同时返回，SDK 会一并交给调用方。

各服务另有以下约定：

| 服务 | 约定 |
| --- | --- |
| `ai.embed` | 向量与输入一一对应，顺序相同 |
| `ai.transcribe` | SDK 先为 `@agent` 授权音频，授权失败时不发起调用 |
| `ai.synthesize` | Agent 把返回的音频令牌授权给调用插件，`Voice` 为空时使用模型配置的声音 |
| `ai.rerank` | 每个输入文档对应一项结果，按 `Score` 降序排列，`Index` 从 0 开始 |
| `ai.decide.v2` | `Answers` 与 `Questions` 同键。模型拒答时 `Refused` 为 `true`，其余字段为零值 |

`ai.decide.v2` 可以使用 `decision` 或 `chat` 模型。为了让配置界面同时列出两类模型，`@agent/ai.models` 选项来源支持 `"chat,decision"` 形式的类型过滤。

`decide.Request.State` 接受文本、业务结构体、JSON 对象、`[]ai.Part` 或 `message.Chain`。只有显式内容片段和消息链中的媒体会获得只读授权。普通对象按 JSON 传递。图片由支持视觉的模型直接读取，文本模型需要配置图片转述。以下示例中的 `ref` 来自 `media.Upload`。

```go
response, err := decide.Ask(ctx, decide.Request{
    Model: "vision", State: []ai.Part{ai.Text("Check the attached photo."), ai.Image(ai.MediaPart{Token: ref.Token, MIME: "image/png"})},
    Questions: map[string]decide.Question{
        "receipt": {Type: decide.QuestionYesNo, Instructions: "Is this a receipt?"},
    },
})
```

读取 `response.Answers["receipt"].Probability` 前先检查 `err` 和该题的 `Refused`。

## 会话上下文

`agent.context.v2` 返回会话的人格、摘要、近期对话与模型信息。读取不启动 Run，也不写入历史。

- **会话**：请求没有指定时，Agent 从父调用取得。定时任务没有父调用中的会话，必须指定。
- **准入**：Agent 按 `hook_allowed_plugins`（缺省 `["*"]`）检查插件身份，未获准时返回 `PermissionDenied`。
- **成员隔离**：开启 `member_sessions` 后，历史、摘要与用户档案按成员隔离，会话笔记仍由全群共享。Agent 从可信调用上下文取得成员身份，插件不能指定。
- **只有群 SID 的后台任务**：`Summary` 与 `RecentMessages` 为空。

## SDK 包与服务目标

下表列出 Agent 相关 SDK 入口对应的服务目标。目标格式、Schema 标识与能力协商见[服务调用与流式传输](../protocol/services.md)。

| SDK 包 | 入口 | 服务目标 |
| --- | --- | --- |
| `sdk/ai/llm` | `Generate` | `@agent/ai.generate.v2` |
| `sdk/ai/llm` | `GenerateStream` | `@agent/ai.generate.v2.stream` |
| `sdk/ai/embed` | `Text` | `@agent/ai.embed` |
| `sdk/ai/speech` | `Transcribe` | `@agent/ai.transcribe` |
| `sdk/ai/speech` | `Synthesize` | `@agent/ai.synthesize` |
| `sdk/ai/rerank` | `Documents` | `@agent/ai.rerank` |
| `sdk/ai/decide` | `Ask` | `@agent/ai.decide.v2` |
| `sdk/agent/turn` | `Run`、`Get` 和[句柄操作](turn.md) | `@agent/agent.turn.*` |
| `sdk`（配合 `sdk/agent/hook/compact`） | `BeforeAgentCompact`、`AfterAgentCompact` | 本插件的 `agent.hook.beforecompact`（或 `.<id>`）、`agent.hook.aftercompact`（或 `.<id>`） |
| `sdk/agent` | `Run` | `@agent/agent.run.v2` |
| `sdk/agent` | `RunStream` | `@agent/agent.run.v2.stream` |
| `sdk/agent` | `GetContext` | `@agent/agent.context.v2` |
| `sdk`（配合 `sdk/agent/hook`） | `BeforeAgentRun`、`BeforeAgentRequest`、`RewriteAgentResponse`、`RewriteAgentStream`、`BeforeAgentToolCall`、`AfterAgentToolCall`、`OnAgentResponse`、`AfterAgentRun` | 本插件 `agent.hook.<阶段小写>`（可选 `.ID` 追加 `.<id>`）服务，route ID 为 `svc.` 加服务名 |
| `sdk/rpc` | `Discover` | `core.service.discover` |
| `sdk/rpc` | 流式初始调用 | `core.service.stream.call` |
| `sdk/rpc` | 提供方增量 | `core.service.stream.emit` |
| `sdk/rpc` | 接收方回调 | `sdk.service.stream.delta` |
| `sdk/tool` | `List` | `core.tool.list` |
| `sdk/tool` | `Invoke` | `core.tool.invoke` |
| `sdk` | `ToolContext.Terminate` | `core.tool.terminate` |
| `sdk/tool` | `Authorize`、`RequireConfirmation` | `core.tool.confirm` |
| `sdk/tool` | `SyncOperations` | `core.tool.sync_operations` |
| `sdk/tool` | `OperationPolicies` | `core.tool.operation_policies` |
