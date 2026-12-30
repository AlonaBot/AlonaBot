# 主动对话与轮次句柄

本页说明 `agent.turn.*` 服务的提交、控制、状态与交付规则，面向实现 Agent 组件与维护 SDK 的贡献者。
更新时机：轮次服务、状态、事件、保留期或交付规则变化时。

插件决定何时接话。Agent 按目标会话选择人格、记忆、前文、模型、Skills 和工具，并自动发送回复。调用方法见文档站的[主动对话轮次](https://alonabot.github.io/docs/advanced/agent-sdk#主动对话轮次turnrun-与句柄)，字段见 [`sdk/agent/turn`](https://pkg.go.dev/github.com/AlonaBot/AlonaBot/sdk/agent/turn) 的 go doc。

## 提交

- **目标会话**：请求中的 `Session` 优先。省略时，SDK 从聊天 Handler 取得，服务也可以从可信父调用解析。定时任务必须指定。
- **后台任务**按插件权限执行。目标是群聊时只使用公共前文。
- **`Input`** 保存真实事件的消息链。`Instruction` 只在本轮有效，不会记成成员发言。
- **`Metadata`** 交给 [`BeforeAgentRun`](hooks.md)，不进入提示词。

提交、`FollowUp` 和 `Steer` 之前，SDK 为消息链中的媒体向 `@agent` 授权，包括转发和引用快照中的媒体。SDK 只替换副本中的令牌，授权失败时直接返回错误。

Agent 把 `input` 解码为 `message.Chain`。媒体必须在提交调用结束后仍可读取，因此要在入队时处理好它们的有效期。

## 执行与保留

- **归属**：提交成功后，任务由 Agent 持有。
- **顺序**：同一会话的轮次串行执行。工具在同一会话提交后续轮次后必须先返回，再由其他调用等待结果，否则会互相等待。
- **`/new`** 使旧轮次及其后续提交失效。
- **插件重载**后用保存的 ID 重新关联。
- **保留期**从轮次结束时起算，期间可以重复读取结果。任务与结果只保存在 Agent 进程内，Agent 重启后不能再查询。

## 服务

服务前缀为 `@agent/agent.turn.`，引用和追加请求都用 `run_id` 定位。

| 操作与后缀 | JSON 输入 → 输出 | 语义 |
| --- | --- | --- |
| `Run` / `run.v2` | Submission → Reference | 返回新 ID |
| `Get` / `get.v2` | Reference → Reference | 核对原插件身份及保留状态 |
| `Status` / `status` | Reference → Status | 查询最新状态 |
| `Result` / `result.v2` | Reference → Result | 取消 ctx 只结束等待；错误可随部分结果返回 |
| `Events` / `events.v2` | Reference → Event 流 → Status | 实时订阅，无回放；回调报错或 ctx 取消只结束订阅，之后仍可查结果 |
| `Cancel` / `cancel` | Reference → Status | 停止后续工作，保留已生效操作和部分结果 |
| `FollowUp` / `follow_up.v2` | Addition → Reference | 在原会话排队，继承自动交付，返回新 ID |
| `Steer` / `steer.v2` | Addition → SteerReceipt | `accepted` 已接收，`rejected` 拒绝时由调用方决定下一步 |

### 状态

| 状态 | 含义 |
| --- | --- |
| `queued`、`running` | 排队、运行 |
| `completed` | 正常完成 |
| `silent` | 明确选择沉默。异常的空响应按失败处理 |
| `failed`、`cancelled` | 失败、已取消 |
| `interrupted` | 已知的中断 |

### 事件与结果

事件沿用 Run 的文本与工具事件，另外增加三种：

| 事件 | 携带 |
| --- | --- |
| `output_ready` | 准备发送的候选文本 |
| `sent` | 一次投递的结果 |
| `ended` | 终态 |

结果把候选输出与投递记录分开保存。投递记录按顺序列出各段文本、平台接受的消息句柄和失败原因。**对话历史只记录平台实际接受的内容。**

### 错误

| 错误 | 含义 |
| --- | --- |
| `PermissionDenied` | 不是创建该轮次的插件，或没有权限 |
| `NotFound` | 轮次已过期或不存在，也可能是[服务没有注册](README.md#可用状态) |
| `Unavailable` | 服务中断 |
