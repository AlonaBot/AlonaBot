# Agent API

本目录说明 Agent 组件的模型服务、Run、主动对话、钩子、会话上下文契约，以及各项接口的可用状态和服务目标，面向编写 Agent 以及调用 Agent 能力的组件作者。
更新时机：新增、改名或删除本目录的页面，或 Agent 接口的实现状态、会话上下文与模型服务契约、服务目标变化时。

| 页面 | 内容 |
| --- | --- |
| [`generate-run.md`](generate-run.md) | llm.Generate 与 agent.Run 的请求、结果与流式模式 |
| [`turn.md`](turn.md) | 主动对话、轮次句柄与自动交付 |
| [`hooks.md`](hooks.md) | AI 钩子、提示词注入与响应观察 |

## 可用状态

`sdk/ai` 提供模型服务的公共类型，各子包通过 RPC 调用当前 Agent。工具循环、钩子调度、轮次管理和自动交付由配套 Agent 执行。Core 提供服务发现、角色授权、回调重入与流式传输，按会话协商启用。

SDK 已提供 `llm.Generate`、`embed.Text` 以及[语音、重排与决策服务](#语音重排与决策服务)的调用入口。插件通过 `OnSleep` 处理 `STOPPING(IDLE)`，见[插件休眠](../management/conversations/hibernation.md)。

### 未支持的能力

依赖尚未实现的能力时，沿用 capability 协商返回明确的未支持错误；Agent 服务尚未注册时保留 `NotFound`。文档分别标注“契约已定义”和“运行时已支持”。

## 向量生成

`embed.Text(ctx context.Context, req embed.Request) (embed.Response, error)` 直接调用 `embed.Service`，目标为 `@agent/ai.embed`（`embed.ServiceName = "ai.embed"`）。

### 请求与响应

`embed.Request` 包含 Inputs []string（inputs，至少一条）与 Model string（model,omitempty，空值使用 Agent 全局 embedding_model）。

`embed.Response` 包含 Vectors [][]float32（vectors，与输入同序）、Model string（model，实际模型配置名）、InputTokens *int（input_tokens,omitempty，Provider 未提供时缺失，提供零时保留）。

### 校验与 Schema

输入校验归 Agent。Schema ID 分别为 github.com/AlonaBot/AlonaBot/sdk/ai/embed.Request 与 github.com/AlonaBot/AlonaBot/sdk/ai/embed.Response，版本均为 1。

## 语音、重排与决策服务

以下四个模型调用入口需要配套 Agent 注册相应服务。插件每次调用都要在 `Model` 中指定模型配置名。Agent 校验输入和模型类型，并在响应的 `Model` 中返回实际使用的配置名。服务返回错误时，SDK 会一并返回已收到的有效结果。

### 语音识别

`speech.Transcribe` 将 `Audio` 中的语音转写为 `Text`。SDK 先用 `media.Grant` 为 Agent 授权，再将新令牌放入请求副本。授权失败时直接返回错误，调用方保留原令牌。

### 语音合成

`speech.Synthesize` 将 `Text` 合成为 `Audio`。`Voice` 留空时使用模型配置的声音。Agent 将 `Audio.Token` 授权给调用插件。有当前会话时，插件可将令牌作为 `message.MediaSource` 的 `MediaRef`，直接向该会话发送语音。

### 文档重排

`rerank.Documents` 按 `Query` 与各文档的相关性对 `Documents` 排序。`Results` 按 `Score` 降序排列，每个输入文档对应一项。用 `Index` 从原始 `Documents` 取回文档，下标从 0 开始。

### 决策

`decide.Ask` 针对同一段 `Input` 回答 `Questions` 中的具名问题。`Model` 可选 `decision` 或 `chat` 模型。配套 Agent 的 `@agent/ai.models` 选项来源支持将 `options_from.filter.type` 设为 `"chat,decision"`。对话模型自行估计概率，结果未经校准。

`Answers` 与 `Questions` 同键。逐题先检查 `Refused`，为 `true` 时模型拒答，其余字段均为零值。正常回答的 `Probability` 或 `Score` 恰为 0 时，JSON 可省略该字段，SDK 解码后仍为 0。`InputTokens` 仅在供应商报告用量时提供。

| 题型 | 输入 | 回答 |
| --- | --- | --- |
| `yes_no` | `Instructions` 描述判断条件 | `Probability` 为回答“是”的概率 |
| `choice` | `Choices` 至少两项，选项名对应的说明可为空 | `Choice` 为概率最高的选项，`Probabilities` 按选项名索引 |
| `score` | `Levels` 至少两级，从低到高排列 | `Score` 为从 0 开始的等级下标按概率加权的平均值，`Probabilities` 以 `"0"`、`"1"` 等为键 |

## 会话上下文

插件调用 `agent.GetContext` 获取 `agent.Context`。读取不启动 Run，也不写入历史。SDK 通过 `agent.ContextService` 调用 `@agent/agent.context`，官方 Agent 服务端另行实现。

`Session` 留空时由 Agent 从父调用取得会话。定时任务显式传入 `agent.ContextRequest{Session: session}`，其中 `session` 为会话 SID。两种调用都由 Agent 按 `hook_allowed_plugins`（默认 `["*"]`）检查插件身份，未获准返回 `errcode.PermissionDenied`。

### 返回字段

- `PersonaName` 是人格的稳定标识，`PersonaPrompt` 是人格提示。
- `Summary` 是较早对话的压缩摘要，`RecentMessages` 是近期对话。开启成员独立会话（`member_sessions`）时，历史、摘要与用户档案按成员隔离，会话笔记仍由全群共享。Agent 从可信调用上下文取得成员身份，插件不能自行指定。仅凭群 SID 读取历史的后台任务只能取得群聊归档消息，`Summary` 与 `RecentMessages` 均为空。
- `ArchivedMessages` 来自 [Core 长期消息归档](../message/history.md)。归档关闭时 `ArchiveAvailable` 为 `false`，其他字段仍可读取。`ArchiveAvailable` 为 `true` 且列表为空，表示本次查询没有取得符合条件的归档消息。归档可能存在写入缺口，列表不保证覆盖全部历史消息。`RecentMessages` 是 `[]llm.Message`；`ArchivedMessages` 是 `[]agent.HistoryMessage`，按时间从早到晚排列，保留平台消息 ID、发言人 ID、显示名和时间；`Chain` 是 `message.Chain` 的 JSON，由调用方自行解码（自定义编码无法推断服务 Schema）。
- `ConfiguredModel` 是配置模型，`LastUsedModel` 是最近一次实际使用的模型，尚未调用时为空。`ReasoningEffort` 表示思考等级，未知时为空字符串。

## SDK 包与服务目标

下表列出 Agent 相关 SDK 入口对应的服务目标。目标格式、Schema 标识与能力协商见[服务调用与流式传输](../protocol/services.md)。

| SDK 包 | 入口 | 服务目标 |
| --- | --- | --- |
| `sdk/ai/llm` | `Generate` | `@agent/ai.generate` |
| `sdk/ai/llm` | `GenerateStream` | `@agent/ai.generate.stream` |
| `sdk/ai/embed` | `Text` | `@agent/ai.embed` |
| `sdk/ai/speech` | `Transcribe` | `@agent/ai.transcribe` |
| `sdk/ai/speech` | `Synthesize` | `@agent/ai.synthesize` |
| `sdk/ai/rerank` | `Documents` | `@agent/ai.rerank` |
| `sdk/ai/decide` | `Ask` | `@agent/ai.decide` |
| `sdk/agent/turn` | `Run`、`Get` 和[句柄操作](turn.md) | `@agent/agent.turn.*` |
| `sdk/agent/hook/compact` | `Before`、`After` | 本插件的 `agent.hook.beforecompact.<id>`、`agent.hook.aftercompact.<id>` |
| `sdk/agent` | `Run` | `@agent/agent.run` |
| `sdk/agent` | `RunStream` | `@agent/agent.run.stream` |
| `sdk/agent` | `GetContext` | `@agent/agent.context` |
| `sdk/agent/hook` | 在插件上用 `AgentHook` 和 `AgentObserver` 登记[各阶段](hooks.md#阶段接口) | 本插件 `agent.hook.<阶段小写>.<id>` 服务，route ID 为 `svc.` 加服务名 |
| `sdk/rpc` | `Discover` | `core.service.discover` |
| `sdk/rpc` | 流式初始调用 | `core.service.stream.call` |
| `sdk/rpc` | 提供方增量 | `core.service.stream.emit` |
| `sdk/rpc` | 接收方回调 | `sdk.service.stream.delta` |
| `sdk/tool` | `List` | `core.tool.list` |
| `sdk/tool` | `Invoke` | `core.tool.invoke` |
| `sdk/tool` | `Authorize`、`RequireConfirmation` | `core.tool.confirm` |
| `sdk/tool` | `SyncOperations` | `core.tool.sync_operations` |
| `sdk/tool` | `OperationPolicies` | `core.tool.operation_policies` |
