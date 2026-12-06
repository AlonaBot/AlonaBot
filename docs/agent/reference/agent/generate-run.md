# Generate 与 Run

统一采用结构化请求，调用方显式选择完整或流式模式。

```text
llm.Generate(ctx, req Request) (Response, error)
llm.GenerateStream(ctx, req Request, onDelta func(Delta) error) (Response, error)

agent.Run(ctx, req RunRequest) (RunResult, error)
agent.RunStream(ctx, req RunRequest, onEvent func(RunEvent) error) (RunResult, error)
```

`llm.Generate` 完成一次文本生成；`agent.Run` 完成一次可包含多个模型请求和工具执行的 Agent Run。`agent.Run` 使用独立的 `agent.run` 服务契约。

## `llm` 类型

| 类型／字段 | 参数规格 |
|---|---|
| `Message.Role llm.Role` | `user` 或 `assistant` |
| `Message.Text string` | 完整文本 |
| `Request.Messages []Message` | 至少一条消息，按传入顺序使用 |
| `Request.System string` | 当前版本生成的基础系统提示词 |
| `Request.Model string` | 空值使用 Agent 配置的聊天模型 |
| `Request.MaxOutputTokens int` | `0` 使用模型配置值；负数为参数错误 |
| `Response.Text string` | 改写后的完整文本 |
| `Response.Model string` | 实际使用的模型配置名 |
| `Response.StopReason string` | 规范化停止原因；未知原因保留原值 |
| `Response.InputTokens *int` | 缺失表示 Provider 未提供；指针保留实际零值 |
| `Response.OutputTokens *int` | 同上 |
| `Delta.RequestID string` | Agent 分配的模型请求标识 |
| `Delta.Sequence uint64` | 当前请求内从 `0` 开始的交付序号 |
| `Delta.Text string` | 经过流式钩子处理的文本增量 |

流式成功时，`Response.Text` 等于所有成功交付增量的拼接。中途失败时返回已确认的部分结果和错误。

## `agent` 类型

`RunRequest`：

| 字段 | 参数规格 |
|---|---|
| `Input llm.Request` | 初始输入、系统提示词、模型和输出 token 配置 |
| `Tools *ToolSelection` | `nil` 使用当前调用可用的工具目录 |
| `Tools.Names []string` | 非 nil 的选择对象表示仅使用这些完整工具标识；空列表关闭工具 |

Run 的工作上下文保存在当前版本调用内。聊天历史的读取与持久化由 Agent 的对话入口负责；SDK 服务调用本身返回执行结果。

`RunResult`：

| 字段 | 参数规格 |
|---|---|
| `RunID string` | 当前版本执行标识 |
| `Text string` | 当前版本 Run 所有已交付模型文本的拼接 |
| `Steps []RunStep` | 按实际顺序保存模型响应、工具调用及结果 |
| `InputTokens *int` | 全部请求均提供对应用量时返回合计 |
| `OutputTokens *int` | 同上 |

`RunStep` 分为模型步骤和工具步骤，保留对应的 `RequestID`。工具步骤包含完整工具标识、调用 ID、参数、原始结果、提供给模型的结果及执行错误。

`RunEvent` 包含 `RunID`、`RequestID`、序号和事件类型，支持：

- `TextDelta`：文本增量。
- `ToolStarted`：经过钩子处理、即将执行的工具调用。
- `ToolFinished`：工具实际结果及错误。

工具参数以完整 JSON 对象交付。Provider 私有的 replay 数据由 Agent 保留并原样回传。

调用回调返回错误时取消当前版本生成／Run，错误随部分结果返回。SDK 的相关编解码路径须保留协议已有的 `payload + error` 语义。

通过 `tool.Confirm` 提交的操作缺省为 `ALLOW`，直接返回且不发送确认消息，无 Actor 的调用同样适用。管理员通过 `/api/v1/tools/policies` 设置的覆盖与配置文件策略继续生效；`CONFIRM` 要求可信 Actor 与目标。工具服务继续采用自身声明的缺省策略。
