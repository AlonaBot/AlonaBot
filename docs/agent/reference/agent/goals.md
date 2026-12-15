# Goal 管理与恢复

Goal 公共入口放在 `sdk/agent/goal`：

```text
goal.Create(ctx, CreateRequest) (Goal, error)
goal.Get(ctx, id string) (Goal, error)
goal.List(ctx) ([]Goal, error)
goal.Pause(ctx, id string) (Goal, error)
goal.Resume(ctx, id string) (Goal, error)
goal.Cancel(ctx, id string) (Goal, error)
```

## 创建参数与状态

| `CreateRequest` 字段 | 规格 |
|---|---|
| `Condition string` | 必需，描述可验证的完成条件 |
| `Run agent.RunRequest` | 初始执行输入及工具选择 |
| `EvaluatorModel string` | 空值使用当前版本 Run 选定的模型配置，独立发起评估请求 |
| `Checker string` | 可选的确定性验收服务完整目标 |
| `RecoveryPolicy` | 默认 `Manual`；契约预留 `Automatic` |

`Goal` 返回 ID、创建者插件、条件、恢复策略、状态、已执行 Run 数、最新评估、暂停／失败原因，以及创建和更新时间。时间统一使用 `time.Time`，JSON 编码为 RFC3339。

状态为 `Pending`、`Running`、`Paused`、`Completed`、`Failed`、`Cancelled`。

- 默认每次 Run 结束后，由独立模型评估条件和已记录的执行证据。
- 评估结果为 `NotMet`、`Met`、`Impossible`，均包含原因；`NotMet` 的原因作为下一次 Run 的指导。
- 指定 Checker 时，由其结果决定验收。
- 用 `p.AgentHook(goal.Checker, id).Handle(check)` 登记 Checker。回调接收 Goal 条件与已记录的步骤，返回同一评估结构。需要自定义访问范围、权限或重入时，用 `p.RPC(goal.Checker(id))` 登记并显式设置所需选项。
- 运行或评估发生操作错误时暂停并保存原因，等待恢复。
- `Pause` 协作取消当前 Run并保存已确认步骤；`Cancel` 进入终态。
- 管理服务按真实创建者插件归属鉴权；Agent 的交互管理入口使用可信用户权限。

### 持久化与恢复

目标、进度、执行记录和评估记录归 Agent 数据库；调度复用现有动态任务。

默认恢复契约为 `Manual`：重启后，未完成的执行先暂停。`Automatic` 留给 Agent 后续实现，只恢复重启前仍在运行的目标。用户主动暂停的目标等待显式 `Resume`。

恢复从记录继续安排新的 Run；结果未知的副作用工具调用交由后续步骤核实。每个 Run 重新获取位置、温度等注入信息。

## 对话上下文、投递与 Embedding

### 钩子与 Meta

修改与观察钩子都可用 `.Optional()` 标记为可选。缺省为 required，发现服务时通过 `Descriptor.Optional` 读取。

Meta 包含 Session string（json: session,omitempty，会话 SID，仅对话轮次与定时任务有值）、HistoryKey string（history_key,omitempty，Agent 历史键，仅对话轮次有值）、Persona string（persona,omitempty，本轮人格名，内置缺省提示时为空）。

### 回合输入与投递结果

TurnInput 包含 Text string（text，与历史保存一致的用户输入）、Speaker string（speaker,omitempty，发言人用户字符串）、Message string（message,omitempty，触发消息句柄，按钮等无消息时为空）。

RunInput 与 RunOutcome 均包含 Inputs []TurnInput（inputs,omitempty），按到达顺序排列，没有用户输入的 Run 为空。

RunOutcome 另含 Deliveries []Delivery（deliveries,omitempty）与 HistoryWritten bool（history_written，始终编码），记录逐段投递与本轮历史写入结果。

Delivery 包含 Text string（text，实际投递文本）、Messages []string（messages,omitempty，按发送顺序的平台已接受消息句柄）、Failure *agent.Failure（failure,omitempty，未完整投递原因）。

### `llm.Embed`

llm.Embed(ctx context.Context, req llm.EmbedRequest) (llm.EmbedResponse, error) 直接调用 EmbedService，目标为 @agent/llm.embed（EmbedServiceName = "llm.embed"）。

EmbedRequest 包含 Inputs []string（inputs，至少一条）与 Model string（model,omitempty，空值使用 Agent 全局 embedding_model）。

EmbedResponse 包含 Vectors [][]float32（vectors，与输入同序）、Model string（model，实际模型配置名）、InputTokens *int（input_tokens,omitempty，Provider 未提供时缺失，提供零时保留）。

输入校验归 Agent。Schema ID 分别为 github.com/AlonaBot/AlonaBot/sdk/llm.EmbedRequest 与 github.com/AlonaBot/AlonaBot/sdk/llm.EmbedResponse，版本均为 1。
