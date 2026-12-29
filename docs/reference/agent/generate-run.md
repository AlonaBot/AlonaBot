# Generate 与 Run

本页说明 `ai.generate` 与 `agent.run` 及其流式服务的媒体授权、流式交付和部分结果规则，面向实现 Agent 组件与维护 SDK 的贡献者。
更新时机：请求校验、媒体授权、流式事件或部分结果规则变化时。

`ai.generate` 完成一次文本生成。`agent.run` 执行一次可包含多次模型请求和工具调用的 Run，把结果交还调用方，不读写聊天历史，也不自动发送。需要自动发送时使用[主动对话](turn.md)。

调用方法见文档站的[调用大模型](https://alonabot.github.io/docs/advanced/llm)与[工具循环](https://alonabot.github.io/docs/advanced/agent-sdk#工具循环)，字段见 [`sdk/ai/llm`](https://pkg.go.dev/github.com/AlonaBot/AlonaBot/sdk/ai/llm) 与 [`sdk/agent`](https://pkg.go.dev/github.com/AlonaBot/AlonaBot/sdk/agent) 的 go doc。

## 请求

SDK 在发起调用前检查消息数量、角色、输出 token 上限，以及每个附件的 `Token` 和 `MIME`，不符合时返回 `InvalidArgument`。

### 媒体授权

SDK 为每个附件调用 `media.Grant`，向 `@agent` 签发只读令牌，再放入请求副本，调用方原来的令牌不变。授权失败时直接返回错误。

请求只传令牌和元数据，文件内容由 Agent 读取。同一条消息中，附件按切片顺序放在文本之前。

### 模型不支持的媒体

官方 Agent 按附件的来源处理：

| 来源 | 处理 |
| --- | --- |
| 对话中的图片 | 转述为文字 |
| 对话中的其他媒体 | 保留占位 |
| 插件传入的图片 | 用 `image_caption_model` 转述，没有配置时返回 `FailedPrecondition` |
| 插件传入的其他媒体 | 返回 `FailedPrecondition`，错误包含模型名和模态 |

### 工具范围

`Tools` 省略时使用开放给 Agent 的工具，给出名单时只使用其中的工具，空名单关闭工具。调用工具前的托管操作同步与策略核对见[工具服务](../protocol/builtin-services.md#工具服务)。

## 流式交付

| 服务 | 增量 | 序号 |
| --- | --- | --- |
| `ai.generate.stream` | 文本 | 在一次模型请求内从 0 递增 |
| `agent.run.stream` | 文本、工具开始、工具结束 | 在整个 Run 内从 0 递增，`RequestID` 关联模型请求 |

- **工具参数**以完整的 JSON 对象交付，不逐段发送。
- **最终文本**必须等于已交付增量的拼接。不一致时，SDK 保留服务返回的结果并返回 `Internal`。
- **回调返回错误**时，SDK 取消调用。

## 部分结果

结果与错误可以同时返回，SDK 与 Agent 都不能因为出错而丢弃已有结果。

流式调用失败时，SDK 按已成功交付的内容整理结果：

- `Text` 只包含回调已接受的文本。
- Run 没有返回标识和步骤时，SDK 用已交付的文本与工具结果重建步骤。
- 没有收到的模型名和用量留空。

Run 的步骤按实际执行顺序排列。工具步骤同时保存原始结果和模型看到的文字。供应商私有的 `Replay` 数据由 Agent 保管，并原样回传给供应商。
