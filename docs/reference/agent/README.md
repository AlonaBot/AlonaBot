# Agent API

本目录说明 Agent 组件的模型生成、Run、主动对话、钩子、Goal、会话上下文与向量生成契约，以及各项接口的可用状态和服务目标，面向编写 Agent 以及调用 Agent 能力的组件作者。
更新时机：新增、改名或删除本目录的页面，或 Agent 接口的实现状态、会话上下文与向量生成契约、服务目标变化时。

| 页面 | 内容 |
| --- | --- |
| [`generate-run.md`](generate-run.md) | llm.Generate 与 agent.Run 的请求、结果与流式模式 |
| [`turn.md`](turn.md) | 主动对话、轮次句柄与自动交付 |
| [`hooks.md`](hooks.md) | AI 钩子、提示词注入与响应修改 |
| [`goals.md`](goals.md) | Goal 的创建、管理与恢复 |

## 可用状态

四类 Builder、OnSleep、llm.Generate 已提供 SDK 实现。Agent 工具循环、钩子调度、注入、改写及 Goal 执行由 Agent 服务实现；Core 运行时已支持服务发现、重入、角色授权与增量路由，通过对应能力协商启用。

### 交付项

按可用性分两组交付：

| 交付项 | 当前版本完成程度 |
|---|---|
| 四类 matcher builder | 完成 SDK 实现及调用方调整 |
| `OnSleep` | 完成 SDK 实现，消费已有 `STOPPING(IDLE)`，见[插件休眠](../management/conversations/hibernation.md) |
| `llm.Generate` | 完成命名及调用接口调整，复用现有生成服务 |
| `agent.Run`、AI 钩子、流式接口、Goal | 定义完整接口、数据契约及 SDK 调用／注册入口 |
| [主动对话](turn.md)、`RunPatch.Skip` | SDK 契约已提供；轮次管理、钩子执行与自动交付需要配套 Agent。官方 Agent 还需补注册 `agent.run` 和 `agent.run.stream`。 |
| 服务发现、角色授权、回调重入、流式传输 | Core 运行时已支持，按会话协商四项能力 @1 |

### 未支持的能力

依赖尚未实现的能力时，沿用 capability 协商返回明确的未支持错误；Agent 服务尚未注册时保留 `NotFound`。文档分别标注“契约已定义”和“运行时已支持”。

## 向量生成

`llm.Embed(ctx context.Context, req llm.EmbedRequest) (llm.EmbedResponse, error)` 直接调用 EmbedService，目标为 `@agent/llm.embed`（`EmbedServiceName = "llm.embed"`）。

### 请求与响应

EmbedRequest 包含 Inputs []string（inputs，至少一条）与 Model string（model,omitempty，空值使用 Agent 全局 embedding_model）。

EmbedResponse 包含 Vectors [][]float32（vectors，与输入同序）、Model string（model，实际模型配置名）、InputTokens *int（input_tokens,omitempty，Provider 未提供时缺失，提供零时保留）。

### 校验与 Schema

输入校验归 Agent。Schema ID 分别为 github.com/AlonaBot/AlonaBot/sdk/llm.EmbedRequest 与 github.com/AlonaBot/AlonaBot/sdk/llm.EmbedResponse，版本均为 1。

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
| `sdk/llm` | `Generate` | `@agent/llm.generate` |
| `sdk/llm` | `GenerateStream` | `@agent/llm.generate.stream` |
| `sdk/agent` | `Run` | `@agent/agent.run` |
| `sdk/agent` | `RunStream` | `@agent/agent.run.stream` |
| `sdk/agent` | `GetContext` | `@agent/agent.context` |
| `sdk/agent/hook` | 在插件上用 `AgentHook` 和 `AgentObserver` 登记[各阶段](hooks.md#阶段接口) | 本插件 `agent.hook.<阶段小写>.<id>` 服务，route ID 为 `svc.` 加服务名 |
| `sdk/agent/goal` | `Create` | `@agent/goal.create` |
| `sdk/agent/goal` | `Get` | `@agent/goal.get` |
| `sdk/agent/goal` | `List` | `@agent/goal.list` |
| `sdk/agent/goal` | `Pause` | `@agent/goal.pause` |
| `sdk/agent/goal` | `Resume` | `@agent/goal.resume` |
| `sdk/agent/goal` | `Cancel` | `@agent/goal.cancel` |
| `sdk/agent/goal` | `p.AgentHook(goal.Checker, id)` | 本插件 `goal.checker.<id>` |
| `sdk/rpc` | `Discover` | `core.service.discover` |
| `sdk/rpc` | 流式初始调用 | `core.service.stream.call` |
| `sdk/rpc` | 提供方增量 | `core.service.stream.emit` |
| `sdk/rpc` | 接收方回调 | `sdk.service.stream.delta` |
| `sdk/tool` | `List` | `core.tool.list` |
| `sdk/tool` | `Invoke` | `core.tool.invoke` |
| `sdk/tool` | `Authorize`、`RequireConfirmation` | `core.tool.confirm` |
| `sdk/tool` | `SyncOperations` | `core.tool.sync_operations` |
| `sdk/tool` | `OperationPolicies` | `core.tool.operation_policies` |
