# Generate 与 Run

本页说明 `ai.generate.v2` 与 `agent.run.v2` 及其流式服务的媒体授权、流式交付和部分结果规则，面向实现 Agent 组件与维护 SDK 的贡献者。
更新时机：请求校验、媒体授权、流式事件或部分结果规则变化时。

`ai.generate.v2` 完成一次生成。`agent.run.v2` 执行一次可包含多次模型请求和工具调用的 Run，把结果交还调用方，不读写聊天历史，也不自动发送。需要自动发送时使用[主动对话](turn.md)。

调用方法见文档站的[调用大模型](https://alonabot.github.io/docs/advanced/llm)与[工具循环](https://alonabot.github.io/docs/advanced/agent-sdk#工具循环)，字段见 [`sdk/ai/llm`](https://pkg.go.dev/github.com/AlonaBot/AlonaBot/sdk/ai/llm) 与 [`sdk/agent`](https://pkg.go.dev/github.com/AlonaBot/AlonaBot/sdk/agent) 的 go doc。

## 请求

SDK 在发起调用前检查消息数量、角色、输出 token 上限，以及每个附件的 `Token` 和 `MIME`，不符合时返回 `InvalidArgument`。

### 媒体授权

SDK 为每个附件调用 `media.Grant`，向 `@agent` 签发只读令牌，再放入请求副本，调用方原来的令牌不变。授权失败时直接返回错误。

请求只传令牌和元数据，文件内容由 Agent 读取。`llm.Generate` 和 `GenerateStream` 接受字符串、`[]ai.Part`、`message.Chain` 或 `llm.Request`。`llm.User` 和 `llm.Assistant` 也可接收前三种输入。文本与附件按原始顺序传递。

生成媒体由 Agent 上传，调用插件可读取，并可发回当前完整目标。`resp.Text()` 提取文字，`c.Send(resp.Chain())` 发送整链。命令首回复需要装饰时传入 `send.Options{ReplyConfig: true}`。

### 模型不支持的媒体

官方 Agent 按附件的来源处理：

| 来源 | 处理 |
| --- | --- |
| 对话中的图片 | 转述为文字 |
| 对话中的其他媒体 | 保留占位 |
| 插件传入的图片 | 用 `image_caption_model` 转述，没有配置时返回 `FailedPrecondition` |
| 插件传入的音频 | 有 `audio_transcription_model` 时转写 |
| 其余缺少处理能力的插件输入 | 返回 `FailedPrecondition`，错误包含模型名和模态 |

### 工具范围

`Tools` 省略时使用开放给 Agent 的工具，给出名单时只使用其中的工具，空名单关闭工具。调用工具前的托管操作同步与策略核对见[工具服务](../protocol/builtin-services.md#工具服务)。

## 流式交付

| 服务 | 增量 | 序号 |
| --- | --- | --- |
| `ai.generate.v2.stream` | 文本或完整媒体引用 | 在一次模型请求内从 0 递增 |
| `agent.run.v2.stream` | 文本、媒体、工具开始、工具结束 | 在整个 Run 内从 0 递增，`RequestID` 关联模型请求 |

- **工具参数**以完整的 JSON 对象交付，不逐段发送。
- **最终内容**与已交付增量按顺序匹配，允许相邻文本块的切分不同。不一致时，SDK 保留服务返回的结果并返回 `Internal`。
- **回调返回错误**时，SDK 取消调用。

## 部分结果

结果与错误可以同时返回，SDK 与 Agent 都不能因为出错而丢弃已有结果。

流式调用失败时，SDK 按已成功交付的内容整理结果：

- `Content` 只包含回调已接受的片段。
- SDK 用已交付的片段与工具结果重建步骤。
- 没有收到的模型名和用量留空。

Run 的步骤按实际执行顺序排列。工具步骤同时保存原始结果和模型看到的文字。供应商私有的 `Replay` 数据由 Agent 保管，并原样回传给供应商。
