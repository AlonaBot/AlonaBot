# Generate 与 Run

本页说明单次模型生成与多步 Agent Run 的输入、输出、媒体及流式模式，面向调用 `llm` 与 `agent` 包的组件作者。
更新时机：`llm.Generate`、`agent.Run` 的请求、结果或流式语义变化时。

统一采用结构化请求，调用方显式选择完整或流式模式。

```text
llm.Generate(ctx, req Request) (Response, error)
llm.GenerateStream(ctx, req Request, onDelta func(Delta) error) (Response, error)

agent.Run(ctx, req RunRequest) (RunResult, error)
agent.RunStream(ctx, req RunRequest, onEvent func(RunEvent) error) (RunResult, error)
```

`llm.Generate` 完成一次文本生成；`agent.Run` 完成一次可包含多个模型请求和工具执行的 Agent Run。`agent.Run` 使用独立的 `agent.run` 服务契约。

## `llm` 类型

### `Message`

| 类型／字段 | 参数规格 |
|---|---|
| `Message.Role llm.Role` | `user` 或 `assistant` |
| `Message.Text string` | 完整文本 |
| `Message.Media []llm.MediaPart` | 按切片顺序放在同一条消息的文本之前；需要穿插说明时拆成多条消息 |

### `Request`

| 类型／字段 | 参数规格 |
|---|---|
| `Request.Messages []Message` | 至少一条消息，按传入顺序使用 |
| `Request.System string` | 当前版本生成的基础系统提示词 |
| `Request.Model string` | 空值使用 Agent 配置的聊天模型 |
| `Request.MaxOutputTokens int` | `0` 使用模型配置值；负数为参数错误 |

### `Response`

| 类型／字段 | 参数规格 |
|---|---|
| `Response.Text string` | 改写后的完整文本 |
| `Response.Model string` | 实际使用的模型配置名 |
| `Response.StopReason string` | 规范化停止原因；未知原因保留原值 |
| `Response.InputTokens *int` | 缺失表示 Provider 未提供；指针保留实际零值 |
| `Response.OutputTokens *int` | 同上 |

### `Delta`

| 类型／字段 | 参数规格 |
|---|---|
| `Delta.RequestID string` | Agent 分配的模型请求标识 |
| `Delta.Sequence uint64` | 当前请求内从 `0` 开始的交付序号 |
| `Delta.Text string` | 经过流式钩子处理的文本增量 |

流式成功时，`Response.Text` 等于所有成功交付增量的拼接。中途失败时返回已确认的部分结果和错误。

## 媒体输入

每个 `llm.MediaPart` 都要求 `Token` 和 `MIME` 非空，否则 SDK 在授权前返回 `InvalidArgument`。`Size` 以字节计，`Filename` 可选。入站图片可直接取片段的 `Source.Incoming`：

```go
ref := image.Source.Incoming
part := llm.MediaPart{Token: ref.Token, MIME: ref.MIME, Size: ref.Size}
req := llm.Request{Messages: []llm.Message{{Role: llm.RoleUser, Media: []llm.MediaPart{part}, Text: "描述这张图片。"}}}
response, err := llm.Generate(c, req)
```

插件生成的文件先经 `media.Upload` 上传：

```go
ref, err := media.Upload(c, f, "application/pdf")
if err != nil {
    return err
}
response, err := llm.Generate(c, llm.Request{Messages: []llm.Message{{
    Role: llm.RoleUser, Text: "Summarize this document.",
    Media: []llm.MediaPart{{Token: ref.Token, MIME: ref.MIME, Size: ref.Size, Filename: "report.pdf"}},
}}})
```

### 媒体授权

`Generate`、`GenerateStream`、`Run` 和 `RunStream` 先校验请求，再通过 `media.Grant` 为 `@agent` 签发只读 token。Core 按服务别名解析接收组件，沿用原有 Session 和实例权限检查。SDK 只在请求副本中替换 token，授权失败时直接返回错误。请求只传引用和元数据，文件内容由 Agent 读取。

### 模态与模型支持

`MediaPart.Modality()` 按 MIME 将 `image/*`、`video/*`、`audio/*` 分别归为 `image`、`video`、`audio`，其余归为 `file`。

以下处理由配套 Agent 实现：文本始终支持。对话中不支持的媒体保留占位，图片沿用转述。插件显式传图时，模型不支持则使用 `image_caption_model` 转述，缺少该配置时返回 `FailedPrecondition`；其他不支持的模态返回带模型名和模态的 `FailedPrecondition`。

## `agent` 类型

### `RunRequest`

| 字段 | 参数规格 |
|---|---|
| `Input llm.Request` | 初始输入、系统提示词、模型和输出 token 配置 |
| `Tools *ToolSelection` | `nil` 使用当前调用可用的工具目录 |
| `Tools.Names []string` | 非 nil 的选择对象表示仅使用这些完整工具标识；空列表关闭工具 |

Run 的工作上下文保存在当前版本调用内。聊天历史的读取与持久化由 Agent 的对话入口负责；SDK 服务调用本身返回执行结果。

### `RunResult`

| 字段 | 参数规格 |
|---|---|
| `RunID string` | 当前版本执行标识 |
| `Text string` | 当前版本 Run 所有已交付模型文本的拼接 |
| `Steps []RunStep` | 按实际顺序保存模型响应、工具调用及结果 |
| `InputTokens *int` | 全部请求均提供对应用量时返回合计 |
| `OutputTokens *int` | 同上 |

### `RunStep`

`RunStep` 分为模型步骤和工具步骤，保留对应的 `RequestID`。工具步骤包含完整工具标识、调用 ID、参数、原始结果、提供给模型的结果及执行错误。

### 步骤字段

`RunStep.Kind` 为 `model` 或 `tool`，恰好设置 `Model *llm.Response` 或 `Tool *agent.ToolResult`。

ToolCall 的 Name 是完整目标，CallID 是 Provider 工具调用标识，Arguments 为完整 JSON 对象。ToolResult 的 Call 保留实际执行参数，Raw 保留原始 JSON 结果，Text 为模型可见文本，Failure 可选。Failure.Code 保存错误码，Message 保存完整原因。

### `RunEvent`

`RunEvent` 包含 `RunID`、`RequestID`、序号和事件类型，支持：

- `TextDelta`：文本增量。
- `ToolStarted`：经过钩子处理、即将执行的工具调用。
- `ToolFinished`：工具实际结果及错误。

工具参数以完整 JSON 对象交付。Provider 私有的 replay 数据由 Agent 保留并原样回传。

RunEvent.Kind 为 `text_delta/tool_started/tool_finished`，分别使用 Text、Call、Result；Sequence 在整个 Run 内从零递增，RequestID 关联模型请求。RunStep 的顺序是实际执行顺序。

### 流式回调错误

调用回调返回错误时取消当前版本生成／Run，错误随部分结果返回。SDK 的相关编解码路径须保留协议已有的 `payload + error` 语义。

### 取消后的流式结果

调用取消使最终响应来不及时，GenerateStream 保留成功回调的文本，RunStream 保留成功事件的 RunID、模型文本及 ToolFinished 记录；尚未取得的模型身份和用量留空。成功终态的汇总文本须与已交付文本一致。

## 托管操作与生命周期

Agent 调用前同步托管操作并核对工具策略所用的固定服务见[工具服务](../protocol/builtin-services.md#工具服务)，SDK 用法见 [`sdk/tool`](https://pkg.go.dev/github.com/AlonaBot/AlonaBot/sdk/tool)；`OnActivated` 的执行时机见[生命周期回调](https://alonabot.github.io/docs/advanced/hooks#lifecycle-callbacks)。
