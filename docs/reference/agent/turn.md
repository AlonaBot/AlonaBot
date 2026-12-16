# 主动对话与轮次句柄

插件决定何时接话，Agent 按目标会话选择人格、记忆、前文、模型、Skills 和工具，并自动发送。只需一次模型请求或自行组织工具任务时，选用 [Generate 或 Run](generate-run.md)。独立 Run 使用调用方可访问的工具，不读写聊天历史。

```go
turn, err := agent.RunTurn(c, agent.TurnRequest{
    Instruction: "根据当前群聊自然接话，没必要时保持沉默。",
})
if err != nil {
    return err
}
return rememberTurn(turn.ID())
```

传入聊天 Handler 的 `c` 时，SDK 从 `Session()` 取聊天 SID；显式 `Session` 优先。定时任务须指定 `Session`。缺省目标由服务根据可信父调用解析。后台任务按插件权限执行，群目标只用公共前文。`Input` 放真实事件的 `message.Chain`，`Instruction` 仅本轮有效，避免记成成员发言。`Metadata` 供 [BeforeRun](hooks.md) 读取，不进入提示词。

提交、FollowUp 和 Steer 在调用前为图片、视频、语音、文件及转发和引用快照中的 Incoming、MediaRef 向 `@agent` 授权。SDK 只替换副本中的 token，授权失败直接返回。服务端将 `input` 的原生 JSON 解码为 `message.Chain`，入队时确保媒体在调用结束后仍可读取。

## 观察和控制

提交成功后由 Agent 持有任务。同一实际会话串行执行，工具提交同会话后续任务后须先返回，再由其他调用等待结果。`/new` 使旧轮次及其后续提交失效。插件重载后用 `agent.GetTurn(ctx, id)` 重新关联；任务与最终结果只保留在 Agent 进程内。

服务前缀为 `@agent/agent.turn.`。下表省略 `agent.` 包名，引用和追加请求均以 `run_id` 定位。

| 操作与后缀 | JSON 输入 → 输出 | 语义 |
| --- | --- | --- |
| `RunTurn` / `run` | TurnSubmission → TurnReference | 返回新 ID |
| `GetTurn` / `get` | TurnReference → TurnReference | 核对原插件身份及保留状态 |
| `Status` / `status` | TurnReference → TurnStatus | 查询最新状态 |
| `Result` / `result` | TurnReference → TurnResult | 取消 ctx 只结束等待；错误可随部分结果返回 |
| `Events` / `events` | TurnReference → TurnEvent 流 → TurnStatus | 实时订阅，无回放；回调报错或 ctx 取消只结束订阅，之后仍可查结果 |
| `Cancel` / `cancel` | TurnReference → TurnStatus | 停止后续工作，保留已生效操作和部分结果 |
| `FollowUp` / `follow_up` | TurnAddition → TurnReference | 在原会话排队，继承自动交付，返回新 ID |
| `Steer` / `steer` | TurnAddition → SteerReceipt | `accepted` 已接收，`consumed` 已消费，`rejected` 拒绝时由调用方决定下一步 |

`queued`、`running`、`pending_delivery` 分别表示排队、运行、待发送。终态为 `completed`、`silent`、`failed`、`cancelled`、`interrupted`。`silent` 表示明确选择沉默，异常空响应按失败处理。`interrupted` 描述已知中断，跨 Agent 重启查询需另行支持。

事件复用 `TextDelta`、`ToolStarted`、`ToolFinished`；`TurnOutputReady` 提供候选 `Text`，`TurnSent` 提供 `Delivery`，`TurnEnded` 提供终态 `Status`。`TurnResult.Run` 保留完整候选文本、步骤及已知用量，`Model` 为实际最终模型。`Deliveries` 按顺序保留各段文本、平台接受的消息句柄和失败原因。对话历史只记平台实际接受的内容。

用 `errcode.Of(err)` 区分 `PermissionDenied`（无权）、`NotFound`（轮次过期或不存在）与 `Unavailable`（服务中断）。服务尚未注册时 Core 也会返回 `NotFound`，见[可用状态](README.md#可用状态)。
